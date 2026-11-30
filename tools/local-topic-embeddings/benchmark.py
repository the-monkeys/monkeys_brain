"""Run fixed synthetic holdout + HTTP bounds against the local TEST helper only."""
import argparse
import hashlib
import json
import math
from pathlib import Path
import statistics
import time
import urllib.request
import urllib.error
from urllib.parse import urlparse

import server

def run(base, output):
    address = urlparse(base)
    if address.scheme != "http" or address.hostname != "127.0.0.1" or address.path or address.query or address.fragment or address.username:
        raise ValueError("only a loopback helper origin is allowed")
    source = Path(__file__).with_name("benchmark-v1.json")
    data = json.loads(source.read_text("utf-8"))
    endpoint = base + server.ENDPOINT
    with urllib.request.urlopen(endpoint, timeout=10) as response:
        metadata = json.load(response)
    assert metadata["endpoints"][0]["service"] == "monkeys-local-onnx"
    assert metadata["endpoints"][0]["service_settings"]["model_id"] == server.MODEL_ID
    timings = []
    def embed(texts):
        started = time.perf_counter()
        request = urllib.request.Request(endpoint, data=json.dumps({"input": texts, "input_type": "ingest"}, ensure_ascii=False).encode("utf-8"),
                                         headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(request, timeout=45) as response:
            reply = json.load(response)
        assert reply["model_id"] == server.MODEL_ID
        vectors = [item["embedding"] for item in reply["text_embedding"]]
        assert len(vectors) == len(texts)
        for vector in vectors:
            assert len(vector) == 384 and all(math.isfinite(v) for v in vector)
            assert abs(math.sqrt(sum(v*v for v in vector))-1) < 1e-5
        timings.append({"inputs": len(texts), "milliseconds": round((time.perf_counter()-started)*1000,2)})
        return vectors
    prototypes = embed([item["text"] for item in data["prototypes"]])
    vectors = []
    for offset in range(0,len(data["examples"]),16):
        vectors.extend(embed([item["text"] for item in data["examples"][offset:offset+16]]))
    rows = []
    for item, vector in zip(data["examples"],vectors):
        scores = sorted([(sum(x*y for x,y in zip(vector,proto)), data["prototypes"][i]["id"])
                         for i,proto in enumerate(prototypes)], reverse=True)
        margin = scores[0][0]-scores[1][0]
        accepted = scores[0][0] >= data["thresholds"]["minimum_similarity"] and margin >= data["thresholds"]["minimum_margin"]
        rows.append({"id":item["id"], "kind":item["kind"], "language":item["language"], "expected":item.get("label"),
                     "prediction":scores[0][1], "accepted":accepted, "similarity":scores[0][0], "margin":margin,
                     "scores":dict((label,score) for score,label in scores)})
    clear = [r for r in rows if r["kind"]=="clear"]
    accepted = [r for r in clear if r["accepted"]]
    metrics = {"clear_examples":len(clear), "top1_correct":sum(r["prediction"]==r["expected"] for r in clear),
               "top1_accuracy":sum(r["prediction"]==r["expected"] for r in clear)/len(clear),
               "accepted_clear":len(accepted), "coverage":len(accepted)/len(clear),
               "accepted_accuracy":sum(r["prediction"]==r["expected"] for r in accepted)/len(accepted) if accepted else None,
               "languages":{}, "audit":{}}
    for language in ("en",):
        selected = [r for r in clear if r["language"]==language]
        metrics["languages"][language]={"examples":len(selected),"top1_correct":sum(r["prediction"]==r["expected"] for r in selected),
                                       "accepted":sum(r["accepted"] for r in selected)}
    for kind in ("ambiguous","mixed"):
        selected = [r for r in rows if r["kind"]==kind]
        metrics["audit"][kind]={"examples":len(selected),"abstained":sum(not r["accepted"] for r in selected)}
    bounds = []
    for name, raw, expected in [
        ("token_overflow", json.dumps({"input":["word "*600]}).encode(),413),
        ("byte_overflow",json.dumps({"input":["x"*8193]}).encode(),413),
        ("too_many",json.dumps({"input":["x"]*17}).encode(),422),
        ("duplicate_key",b'{"input":["a"],"input":["b"]}',400),
        ("unknown_key",b'{"input":["LOCAL_NO_RAW_TEXT_SENTINEL"],"extra":true}',422),
    ]:
        request = urllib.request.Request(endpoint,data=raw,headers={"Content-Type":"application/json"})
        try:
            urllib.request.urlopen(request,timeout=10)
            status = 200
        except urllib.error.HTTPError as error:
            status = error.code
            assert "LOCAL_NO_RAW_TEXT_SENTINEL" not in error.read().decode()
        assert status == expected, (name,status)
        bounds.append({"case":name,"status":status})
    report={"dataset":data["name"],"dataset_sha256":hashlib.sha256(source.read_bytes()).hexdigest(),
            "model_id":server.MODEL_ID,"thresholds":data["thresholds"],"metrics":metrics,"batches":timings,
            "http_bounds":bounds,"metadata":metadata,"results":rows,"generated_at":time.time(),
            "limitation":"Tiny handcrafted synthetic test. No production quality, capacity or 100000-item claim; no threshold tuning."}
    output.parent.mkdir(parents=True,exist_ok=True)
    output.write_text(json.dumps(report,indent=2,ensure_ascii=False),"utf-8")
    print(json.dumps({"dataset":report["dataset"],"metrics":metrics,"batches":timings,"http_bounds":bounds},ensure_ascii=False))

if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--base",default="http://127.0.0.1:19259")
    parser.add_argument("--output",type=Path,default=server.LOCAL/"artifacts/benchmark-english-v1.json")
    args=parser.parse_args()
    run(args.base,args.output)
