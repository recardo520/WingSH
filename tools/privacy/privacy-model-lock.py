#!/usr/bin/env python3
"""Rebuild the embedded optional-model lock from its pinned upstream archives.

No dependency resolution or installers run. URLs, versions and archive digests
come from the reviewed lock; all regular files and symlink targets are indexed.
Usage: python3 tools/privacy/privacy-model-lock.py --cache .cache/privacy/artifacts
"""
import argparse
import gzip
import hashlib
import json
from pathlib import Path
import tarfile
import urllib.request
import zipfile


def digest(data):
    return hashlib.sha256(data).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cache", type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[2]
    output = root / "internal/privacymodel/manifest.json.gz"
    manifest = json.loads(gzip.decompress(output.read_bytes()))
    args.cache.mkdir(parents=True, exist_ok=True)
    for platform, plan in manifest["platforms"].items():
        files = []
        for asset in plan["assets"]:
            cached = args.cache / asset["sha256"]
            if not cached.exists():
                with urllib.request.urlopen(asset["url"], timeout=120) as response:
                    data = response.read(asset["size"] + 1)
                if digest(data) != asset["sha256"] or len(data) != asset["size"]:
                    raise ValueError("upstream integrity mismatch")
                cached.write_bytes(data)
            data = cached.read_bytes()
            if digest(data) != asset["sha256"] or len(data) != asset["size"]:
                raise ValueError("cached integrity mismatch")
            if asset["kind"] == "file":
                files.append({"path": asset["path"], "sha256": asset["sha256"], "size": len(data)})
            elif asset["kind"] == "tar":
                with tarfile.open(cached, "r:gz") as archive:
                    for item in archive:
                        if item.isfile():
                            body = archive.extractfile(item).read()
                            files.append({"path": item.name, "sha256": digest(body), "size": len(body)})
                        elif item.issym():
                            files.append({"path": item.name, "link": item.linkname})
                        elif not item.isdir():
                            raise ValueError("unsupported runtime archive entry")
            elif asset["kind"] == "wheel":
                with zipfile.ZipFile(cached) as archive:
                    for item in archive.infolist():
                        if item.is_dir():
                            continue
                        body = archive.read(item.filename)
                        files.append({"path": "packages/" + item.filename, "sha256": digest(body), "size": len(body)})
            else:
                raise ValueError("unknown asset kind")
        files.sort(key=lambda item: item["path"])
        if len({item["path"] for item in files}) != len(files):
            raise ValueError("overlapping files")
        plan["files"] = files
        print(platform, len(files), "files")
    body = json.dumps(manifest, ensure_ascii=False, separators=(",", ":")).encode()
    output.write_bytes(gzip.compress(body, mtime=0))


if __name__ == "__main__":
    main()
