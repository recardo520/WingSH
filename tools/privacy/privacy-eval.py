#!/usr/bin/env python3
"""Repeatable synthetic entity/offset comparison against the previous ORT worker.

Development-only dependencies: tokenizers==0.22.2, onnxruntime==1.23.2.
Reference generation runs worker.py from --reference-worker (a saved baseline).
No production data or desktop IPC is used.
"""
import argparse
import json
from pathlib import Path
import subprocess
import sys
import time
import sysconfig


def cases():
    result = []
    def add(text, values=()):
        truth = []
        for value, kind in values:
            at = text.index(value)
            truth.append(dict(start=len(text[:at].encode()), end=len(text[:at+len(value)].encode()), kind=kind))
        result.append(dict(text=text, truth=truth))
    unicode_cases = ["", " ", "a b", "1 2", "1  2", "x\t\ty", "hello\nworld", "a\n", "\n",
                     "é e\u0301 ﬁ Ａ ①", "<s>hello<mask>", "😃🦄", "a\x00b", "1\n2",
                     "\u200bA\u00a0B", "👨‍👩‍👧‍👦 e\u0301\u0323", "㈱ ㍿ ㎏ Ⅳ", "x\r\ny", "\t<mask> hello",
                     "abc<unk>def<pad>ghi</s>jkl", "1\u20282", "中文混合English 12345", "a\x1eb", "\ufeffhello"]
    for text in unicode_cases:
        add(text)
    for i in range(24):
        email = f"alice{i}@example.org"
        phone = f"1380013{i:04d}"
        key = "sk-proj-" + "Ab3Cd4Ef5Gh6Ij7Kl8Mn9Op0Qr1St2Uv3Wx4Yz5" + str(i)
        add(f"联系人：张三。联系邮箱：{email}，联系电话：{phone}。", [("张三", "private_person"), (email, "email"), (phone, "phone")])
        add(f"Contact John Smith at {email}; server maintenance begins tomorrow.", [("John Smith", "private_person"), (email, "email")])
        add(f"OPENAI_API_KEY={key}\nDB_PASSWORD=Example-Password-{i}-Only\n", [(key,"common_secret"),(f"Example-Password-{i}-Only","common_secret")])
        add(f'{{"email":"{email}","name":"李四","address":"北京市海淀区中关村大街27号"}}', [(email,"email"),("李四","private_person"),("北京市海淀区中关村大街27号","private_address")])
        add(f"nginx/1.24.0 GET /health HTTP/1.1 200; uptime={i} days; localhost:8080; version=v2.4.1")
        add(f"panic: connection reset by peer\nmain.go:{20+i}\nsystemctl status nginx --no-pager\nexit status 1")
    # Put complete entities near the 510-token boundary and exercise overlap.
    for count in (370, 380, 490, 500, 510, 520):
        value="boundary@example.org"
        add("hello " * count + f"Contact email: {value}.\n",[(value,"email")])
    return result


def launch(command):
    process = subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
    ready = json.loads(process.stdout.readline())
    if not ready.get("ready"):
        process.kill(); process.wait(); raise RuntimeError(f"worker did not become ready: {ready}")
    return process, ready


def exchange(process, text):
    process.stdin.write(json.dumps(dict(text=text), ensure_ascii=True) + "\n")
    process.stdin.flush()
    response = json.loads(process.stdout.readline())
    if "spans" not in response:
        raise RuntimeError(f"inference failed: {response}")
    return response


def stop(process):
    process.stdin.close()
    try:
        process.wait(timeout=10)
    except subprocess.TimeoutExpired:
        process.kill(); process.wait(); raise


def counts(rows, key):
    tp = fp = fn = partial = 0
    for row in rows:
        truth = row["truth"]
        actual = row[key]
        for entity in truth:
            if entity in actual: tp += 1
            else:
                fn += 1
                if any(s["start"] < entity["end"] and s["end"] > entity["start"] for s in actual): partial += 1
        fp += sum(s not in truth for s in actual)
    precision = tp/(tp+fp) if tp+fp else 0
    recall = tp/(tp+fn) if tp+fn else 0
    return dict(tp=tp, fp=fp, fn=fn, partial=partial, precision=precision, recall=recall,
                f1=2*precision*recall/(precision+recall) if precision+recall else 0)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["reference", "compare"])
    parser.add_argument("--model", type=Path, required=True)
    parser.add_argument("--reference", type=Path, required=True)
    parser.add_argument("--reference-worker", type=Path)
    parser.add_argument("--worker", type=Path)
    parser.add_argument("--cache", type=Path)
    parser.add_argument("--cpu", action="store_true")
    parser.add_argument("--report", type=Path)
    args = parser.parse_args()
    if args.action == "reference":
        if args.reference_worker is None:
            parser.error("reference requires --reference-worker pointing to the saved baseline worker")
        from tokenizers import Tokenizer
        tokenizer = Tokenizer.from_file(str(args.model/"tokenizer.json"))
        tokenizer.no_padding(); tokenizer.no_truncation()
        data = cases()
        process, _ = launch([sys.executable, "-I", "-S", "-B", str(args.reference_worker), str(args.model), sysconfig.get_paths()["purelib"]])
        try:
            for i,row in enumerate(data):
                encoded = tokenizer.encode(row["text"], add_special_tokens=False)
                offsets = [len(row["text"][:p].encode()) for p in range(len(row["text"])+1)]
                row["tokens"] = [dict(ID=id,Start=offsets[a],End=offsets[b]) for id,(a,b) in zip(encoded.ids,encoded.offsets)]
                row["reference"] = exchange(process,row["text"])["spans"]
                if i%25 == 0: print(f"reference {i}/{len(data)}",flush=True)
        finally: stop(process)
        args.reference.write_text(json.dumps(data,ensure_ascii=False))
        print(json.dumps(dict(cases=len(data),reference_metrics=counts(data,"reference"))))
        return
    if args.worker is None or args.cache is None:
        parser.error("compare requires --worker and --cache")
    data = json.loads(args.reference.read_text())
    command=[str(args.worker),"--model",str(args.model),"--cache",str(args.cache)]
    if args.cpu: command.append("--cpu")
    process,ready = launch(command)
    elapsed=[];different=[];regressions=[]
    try:
        for i,row in enumerate(data):
            start=time.perf_counter();row["actual"]=exchange(process,row["text"])["spans"];elapsed.append((time.perf_counter()-start)*1000)
            if row["actual"] != row["reference"]: different.append(i)
            for span in row["reference"]:
                if span["kind"]=="common_secret" and not any(s["start"]<=span["start"] and s["end"]>=span["end"] for s in row["actual"]): regressions.append(i)
            if i%25==0: print(f"native {i}/{len(data)}",flush=True)
    finally: stop(process)
    report=dict(cases=len(data),backend=ready,reference_metrics=counts(data,"reference"),actual_metrics=counts(data,"actual"),different_cases=different,credential_regressions=sorted(set(regressions)),median_ms=sorted(elapsed)[len(elapsed)//2],rows=data)
    if args.report: args.report.write_text(json.dumps(report,ensure_ascii=False))
    print(json.dumps({k:v for k,v in report.items() if k!="rows"},ensure_ascii=False))
    if regressions: sys.exit(1)


if __name__=="__main__": main()
