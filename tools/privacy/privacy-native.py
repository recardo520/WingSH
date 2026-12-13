#!/usr/bin/env python3
"""Generate WingSH's fixed AstrLink Core ML program from the pinned ONNX.

Development-only: coremltools==9.0, onnx==1.20.1, numpy. No learned weights
are bundled: the program and blob headers describe where downloaded weights
are dequantized locally. This implements the published BERT architecture;
it does not import or convert another application's inference implementation.
"""
import argparse
import base64
import hashlib
import json
from pathlib import Path
import struct

import coremltools as ct
from coremltools.converters.mil import Builder as mb
from coremltools.converters.mil.mil import types
import numpy as np
import onnx


MODEL_SHA = "0a070d3113615e33ba3b84d6bd486f663a377c04c4b056e7381732179f51832a"
DATA_SHA = "0ba34216ceead01e0ae2dfd8e46d52b67e7aee80b04f722d9b758613a91c0067"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("model", type=Path)
    parser.add_argument("--out", type=Path, default=Path("internal/guardmodel/assets"))
    parser.add_argument("--package", type=Path, help="optional development-only full model package")
    args = parser.parse_args()
    for name, sha in [("model_int8.onnx", MODEL_SHA), ("model_int8.onnx_data", DATA_SHA)]:
        if hashlib.sha256((args.model / name).read_bytes()).hexdigest() != sha:
            raise ValueError("pinned model integrity mismatch")
    model_bytes = (args.model / "model_int8.onnx").read_bytes()
    graph = onnx.load(args.model / "model_int8.onnx", load_external_data=False)
    index = {}
    def fields(message):
        def varint(at):
            value = shift = 0
            while True:
                byte = message[at]; at += 1
                value |= (byte & 127) << shift
                if byte < 128: return value, at
                shift += 7
        at = 0
        while at < len(message):
            tag, at = varint(at)
            wire = tag & 7
            if wire == 0: _, at = varint(at)
            elif wire == 1: at += 8
            elif wire == 5: at += 4
            elif wire == 2:
                size, at = varint(at)
                yield tag >> 3, at, size
                at += size
            else: raise ValueError("unsupported protobuf wire type")
    for tensor in graph.graph.initializer:
        ext = {p.key: p.value for p in tensor.external_data}
        if ext:
            if ext["location"] != "model_int8.onnx_data":
                raise ValueError("unexpected external tensor")
            index[tensor.name] = dict(shape=list(tensor.dims), dtype=tensor.data_type,
                                      offset=int(ext["offset"]), size=int(ext["length"]))
        elif tensor.raw_data:
            serialized = tensor.SerializeToString()
            parent = model_bytes.find(serialized)
            inside = serialized.find(tensor.raw_data)
            if parent < 0 or inside < 0:
                raise ValueError("cannot locate inline tensor")
            index[tensor.name] = dict(shape=list(tensor.dims), dtype=tensor.data_type,
                                      file="model_int8.onnx", offset=parent+inside, size=len(tensor.raw_data))
        elif tensor.float_data or tensor.int32_data:
            serialized = tensor.SerializeToString()
            parent = model_bytes.find(serialized)
            field = 4 if tensor.float_data else 5
            spans = [(at,size) for key,at,size in fields(serialized) if key == field]
            if parent < 0 or len(spans) != 1:
                raise ValueError("cannot locate typed tensor")
            at, size = spans[0]
            index[tensor.name] = dict(shape=list(tensor.dims), dtype=tensor.data_type,
                                      file="model_int8.onnx", encoding="varint" if field == 5 else "",
                                      offset=parent+at, size=size)
    graph = onnx.load(args.model / "model_int8.onnx")
    tensors = {t.name: onnx.numpy_helper.to_array(t) for t in graph.graph.initializer}
    sources = {}

    def const(source, transpose=False, fp32=False):
        value = tensors[source]
        quantized = source.endswith("_quantized")
        if quantized:
            stem = source.removesuffix("_quantized")
            value = ((value.astype(np.float32) - tensors[stem + "_zero_point"].astype(np.float32))
                     * tensors[stem + "_scale"])
        if transpose:
            value = value.T
        value = np.ascontiguousarray(value, dtype=np.float32 if fp32 else np.float16)
        name = "parameter_" + str(len(sources))
        sources[name] = dict(source=source, transpose=transpose, fp32=fp32, quantized=quantized)
        return mb.const(val=value, name=name)

    def norm(x, prefix):
        # BERT's epsilon is too small for FP16; statistics stay in FP32.
        x = mb.cast(x=x, dtype="fp32")
        x = mb.layer_norm(x=x, axes=[-1], epsilon=np.float32(1e-12),
                          gamma=const(prefix + ".weight", fp32=True),
                          beta=const(prefix + ".bias", fp32=True))
        return mb.cast(x=x, dtype="fp16")

    def dense(x, stem, bias):
        return mb.linear(x=x, weight=const(stem + "_quantized", transpose=True), bias=const(bias))

    @mb.program(input_specs=[mb.TensorSpec(shape=(1, 512), dtype=types.int32),
                             mb.TensorSpec(shape=(1, 1, 1, 512), dtype=types.fp16)],
                opset_version=ct.target.macOS13)
    def program(input_ids, attention_bias):
        prefix = "inner.bert.embeddings."
        x = mb.gather(x=const(prefix + "word_embeddings.weight_quantized"), indices=input_ids, axis=0)
        pos = mb.gather(x=const(prefix + "position_embeddings.weight_quantized"),
                        indices=np.arange(512, dtype=np.int32)[None, :], axis=0)
        typ = mb.gather(x=const(prefix + "token_type_embeddings.weight_quantized"),
                        indices=np.zeros((1, 512), dtype=np.int32), axis=0)
        x = norm(mb.add(x=mb.add(x=x, y=typ), y=pos), prefix + "LayerNorm")
        for layer in range(12):
            prefix = f"inner.bert.encoder.layer.{layer}."
            qkv = dense(x, f"Attention_{layer}_qkv_weight", f"Attention_{layer}_qkv_bias")
            q, k, v = mb.split(x=qkv, num_splits=3, axis=-1)
            def heads(t):
                return mb.transpose(x=mb.reshape(x=t, shape=[1, 512, 12, 32]), perm=[0, 2, 1, 3])
            q, k, v = heads(q), heads(k), heads(v)
            scores = mb.matmul(x=q, y=k, transpose_y=True)
            scores = mb.add(x=mb.mul(x=scores, y=np.float16(32 ** -0.5)), y=attention_bias)
            attended = mb.matmul(x=mb.softmax(x=scores, axis=-1), y=v)
            attended = mb.reshape(x=mb.transpose(x=attended, perm=[0, 2, 1, 3]), shape=[1, 512, 384])
            number = 1299 + layer * 16
            attended = dense(attended, f"onnx::MatMul_{number}", prefix + "attention.output.dense.bias")
            x = norm(mb.add(x=x, y=attended), prefix + "attention.output.LayerNorm")
            y = dense(x, f"onnx::MatMul_{number + 1}", prefix + "intermediate.dense.bias")
            y = mb.gelu(x=y, mode="EXACT")
            y = mb.mul(x=y, y=const(f"r15_smooth_inv_s_{layer}"))
            y = dense(y, f"onnx::MatMul_{number + 2}", prefix + "output.dense.bias")
            x = norm(mb.add(x=x, y=y), prefix + "output.LayerNorm")
        x = dense(x, "onnx::MatMul_1478", "inner.classifier.bias")
        return mb.cast(x=x, dtype="fp32", name="logits")

    # Preserve named parameters so every blob has a direct, reviewable source.
    converted = ct.convert(program, source="milinternal", convert_to="mlprogram",
                           minimum_deployment_target=ct.target.macOS13,
                           compute_precision=ct.precision.FLOAT32,
                           pass_pipeline=ct.PassPipeline.EMPTY, skip_model_load=True)
    if args.package:
        converted.save(str(args.package))
    args.out.mkdir(parents=True, exist_ok=True)
    spec = converted.get_spec()
    entries = []
    blob = Path(converted.weights_dir, "weight.bin").read_bytes()
    data_ranges = []
    for function in spec.mlProgram.functions.values():
        for block in function.block_specializations.values():
            for op in block.operations:
                if op.type != "const":
                    continue
                name = op.outputs[0].name
                if name not in sources:
                    continue
                ref = op.attributes["val"].blobFileValue
                if not ref.fileName:
                    raise ValueError("learned parameter unexpectedly inlined")
                offset = ref.offset
                magic, dtype, count, data_offset = struct.unpack_from("<IIQQ", blob, offset)
                if magic != 0xDEADBEEF or dtype not in (1, 2):
                    raise ValueError("unexpected Core ML blob format")
                source = sources[name]
                entries.append(dict(**source, offset=data_offset, size=count))
                data_ranges.append((data_offset, data_offset + count))
    headers = []
    end = 0
    for left, right in sorted(data_ranges):
        if left < end:
            raise ValueError("overlapping parameter blobs")
        headers.append(dict(offset=end, data=base64.b64encode(blob[end:left]).decode()))
        end = right
    headers.append(dict(offset=end, data=base64.b64encode(blob[end:]).decode()))
    # Every blob byte must be accounted for. No learned weight bytes are embedded.
    if len(entries) != len(sources):
        raise ValueError("untracked parameters")
    args.out.joinpath("program.mlmodel").write_bytes(spec.SerializeToString())
    metadata = dict(model_sha=MODEL_SHA, data_sha=DATA_SHA, tensors=index,
                    blob_size=len(blob), headers=headers, parameters=entries,
                    blob_sha=hashlib.sha256(blob).hexdigest())
    args.out.joinpath("layout.json").write_text(json.dumps(metadata, separators=(",", ":")) + "\n")
    print(f"Generated {len(entries)} parameter descriptors; runtime blob {len(blob)} bytes")


if __name__ == "__main__":
    main()
