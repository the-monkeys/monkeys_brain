"""Resource/limit probe: touches only the running owned loopback TEST helper."""
import json
from pathlib import Path
import time
import urllib.request
import urllib.error
import psutil
from tokenizers import Tokenizer
import server

def main():
    state = json.loads((server.LOCAL / "artifacts/server-state.json").read_text())
    process = psutil.Process(state["pid"])
    if not any("local-topic-embeddings" in arg and "server.py" in arg for arg in process.cmdline()):
        raise RuntimeError("state does not identify this owned helper")
    tokenizer = Tokenizer.from_file(str(server.LOCAL / "model-en-minilm/tokenizer.json"))
    tokenizer.no_padding()
    tokenizer.no_truncation()
    text = "word " * 254
    assert len(tokenizer.encode(text).ids) == 256
    url = f'http://127.0.0.1:{state["port"]}' + server.ENDPOINT
    def post(inputs):
        request = urllib.request.Request(url, data=json.dumps({"input": inputs}).encode(), headers={"Content-Type":"application/json"})
        return urllib.request.urlopen(request, timeout=30)
    started = time.perf_counter()
    with post([text] * 16) as response:
        result = json.load(response)
    elapsed = (time.perf_counter()-started)*1000
    assert result["model_id"] == server.MODEL_ID and len(result["text_embedding"]) == 16
    try:
        post(["word " * 255])
        raise AssertionError("257-token input was accepted")
    except urllib.error.HTTPError as error:
        assert error.code == 413
    info = process.memory_info()
    report = {"pid": process.pid, "port": state["port"], "model_id": server.MODEL_ID,
              "inputs":16, "tokens_each":256, "milliseconds":round(elapsed,2),
              "rss_bytes":info.rss, "private_bytes":getattr(info,"private",None),
              "peak_rss_bytes":getattr(info,"peak_wset",info.rss),
              "os_thread_count":process.num_threads(), "cpu_affinity":process.cpu_affinity(),
              "memory_cap_bytes":state["memory_limit_bytes"]}
    (server.LOCAL / "artifacts/resource-probe.json").write_text(json.dumps(report,indent=2),"utf-8")
    print(json.dumps(report))
if __name__ == "__main__":
    main()
