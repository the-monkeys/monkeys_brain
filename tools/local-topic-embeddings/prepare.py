"""Download only the pinned official model assets; runtime never calls this."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
DEFAULT_CACHE = ROOT / "local/semantic-topic-model-20261130/model-en-minilm"
MAX_DOWNLOAD = 750 * 1024 * 1024

def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as source:
        for block in iter(lambda: source.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()

def prepare(cache):
    lock = json.loads(Path(__file__).with_name("model.lock.json").read_text("utf-8"))
    if sum(f["size"] for f in lock["files"]) > MAX_DOWNLOAD:
        raise RuntimeError("pinned model exceeds download budget")
    cache.mkdir(parents=True, exist_ok=True)
    journal_path = cache / "download-budget.json"
    journal = json.loads(journal_path.read_text()) if journal_path.exists() else {"network_bytes": 0}
    for item in lock["files"]:
        target = cache / item["path"]
        target.parent.mkdir(parents=True, exist_ok=True)
        if target.exists():
            if target.stat().st_size != item["size"] or sha256(target) != item["sha256"]:
                raise RuntimeError("existing asset failed verification; no automatic redownload")
            continue
        part = target.with_suffix(target.suffix + ".partial")
        offset = part.stat().st_size if part.exists() else 0
        if journal["network_bytes"] + item["size"] - offset > MAX_DOWNLOAD:
            raise RuntimeError("remaining download exceeds cumulative 750 MiB budget")
        url = f'https://huggingface.co/{lock["repository"]}/resolve/{lock["revision"]}/{item["path"]}'
        headers = {"User-Agent": "monkeys-local-test-model-setup/1"}
        if offset:
            headers["Range"] = f"bytes={offset}-"
        with urllib.request.urlopen(urllib.request.Request(url, headers=headers), timeout=60) as response:
            if offset and response.status != 206:
                raise RuntimeError("server did not honor partial download; refusing duplicate transfer")
            with open(part, "ab") as output:
                while True:
                    block = response.read(1024 * 1024)
                    if not block:
                        break
                    journal["network_bytes"] += len(block)
                    journal_path.write_text(json.dumps(journal), "utf-8")
                    if journal["network_bytes"] > MAX_DOWNLOAD or output.tell() + len(block) > item["size"]:
                        raise RuntimeError("download exceeded declared bound")
                    output.write(block)
        if part.stat().st_size != item["size"] or sha256(part) != item["sha256"]:
            raise RuntimeError("downloaded asset failed SHA256 verification")
        os.replace(part, target)
        print(json.dumps({"verified": item["path"], "bytes": item["size"], "sha256": item["sha256"]}), flush=True)
    receipt = {"repository": lock["repository"], "revision": lock["revision"], "files": lock["files"],
               "total_asset_bytes": sum(f["size"] for f in lock["files"]), **journal}
    (cache / "verified-assets.json").write_text(json.dumps(receipt, indent=2), "utf-8")

if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--cache", type=Path, default=DEFAULT_CACHE)
    prepare(parser.parse_args().cache)
