"""Pinned MiniLM encoding and bounded request validation shared by both launchers."""
import hashlib
import json
import os
from pathlib import Path

for key in ("OMP_NUM_THREADS", "OPENBLAS_NUM_THREADS", "MKL_NUM_THREADS", "NUMEXPR_NUM_THREADS"):
    os.environ[key] = "1"
os.environ["HF_HUB_OFFLINE"] = "1"
os.environ["TRANSFORMERS_OFFLINE"] = "1"

REPOSITORY = "sentence-transformers/all-MiniLM-L6-v2"
REVISION = "1110a243fdf4706b3f48f1d95db1a4f5529b4d41"
PREPROCESSING = "onnx-quint8-avx2-mean-l2-max256-plain-v1"
MODEL_ID = REPOSITORY + "@" + REVISION + "+" + PREPROCESSING
ENDPOINT = "/_inference/text_embedding/monkeys-local-e5"
MAX_BODY = 256 * 1024

class RequestError(Exception):
    def __init__(self, status, reason):
        self.status, self.reason = status, reason

def unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("duplicate JSON key")
        result[key] = value
    return result

def parse_request(raw):
    if len(raw) > MAX_BODY:
        raise RequestError(413, "request_too_large")
    try:
        data = json.loads(raw.decode("utf-8", "strict"), object_pairs_hook=unique_object,
                          parse_constant=lambda _: (_ for _ in ()).throw(ValueError()))
    except (ValueError, UnicodeError, RecursionError):
        raise RequestError(400, "invalid_json") from None
    if not isinstance(data, dict) or set(data) - {"input", "input_type"}:
        raise RequestError(422, "invalid_request")
    if "input_type" in data and data["input_type"] not in ("ingest", "search", "classification"):
        raise RequestError(422, "invalid_input_type")
    texts = data.get("input")
    if not isinstance(texts, list) or not 1 <= len(texts) <= 16:
        raise RequestError(422, "invalid_input_count")
    for text in texts:
        if not isinstance(text, str) or not text.strip():
            raise RequestError(422, "invalid_input")
        try:
            size = len(text.encode("utf-8", "strict"))
        except UnicodeError:
            raise RequestError(422, "invalid_input") from None
        if size > 8192:
            raise RequestError(413, "input_too_large")
    return texts

def prepare_encodings(tokenizer, texts):
    # No truncation/padding is enabled. Count includes special tokens; MiniLM has no E5 query prefix.
    encodings = [tokenizer.encode(text, add_special_tokens=True) for text in texts]
    if any(len(item.ids) > 256 for item in encodings):
        raise RequestError(413, "token_limit_exceeded")
    return encodings

def verify_assets(cache):
    lock = json.loads((Path(__file__).resolve().parents[2] / "tools/local-topic-embeddings/model.lock.json").read_text("utf-8"))
    if lock["revision"] != REVISION or lock["repository"] != REPOSITORY:
        raise RuntimeError("model pin mismatch")
    for item in lock["files"]:
        path = cache / item["path"]
        if path.stat().st_size != item["size"]:
            raise RuntimeError("model asset size mismatch")
        digest = hashlib.sha256()
        with open(path, "rb") as source:
            for block in iter(lambda: source.read(1024 * 1024), b""):
                digest.update(block)
        if digest.hexdigest() != item["sha256"]:
            raise RuntimeError("model asset hash mismatch")

class ONNXEncoder:
    def __init__(self, cache):
        verify_assets(cache)
        import numpy as np
        import onnxruntime as ort
        from tokenizers import Tokenizer
        self.np = np
        pooling = json.loads((cache / "1_Pooling/config.json").read_text("utf-8"))
        sentence_config = json.loads((cache / "sentence_bert_config.json").read_text("utf-8"))
        if pooling.get("pooling_mode_mean_tokens") is not True or pooling.get("word_embedding_dimension") != 384 or sentence_config.get("max_seq_length") != 256:
            raise RuntimeError("pinned pooling/token contract mismatch")
        self.tokenizer = Tokenizer.from_file(str(cache / "tokenizer.json"))
        self.tokenizer.no_truncation()
        self.tokenizer.no_padding()
        options = ort.SessionOptions()
        options.intra_op_num_threads = 1
        options.inter_op_num_threads = 1
        options.execution_mode = ort.ExecutionMode.ORT_SEQUENTIAL
        options.graph_optimization_level = ort.GraphOptimizationLevel.ORT_DISABLE_ALL
        options.enable_cpu_mem_arena = False
        options.enable_mem_pattern = False
        options.log_severity_level = 3
        self.session = ort.InferenceSession(str(cache / "onnx/model_quint8_avx2.onnx"), sess_options=options,
                                            providers=["CPUExecutionProvider"])
        self.input_names = [i.name for i in self.session.get_inputs()]
        if set(self.input_names) - {"input_ids", "attention_mask", "token_type_ids"}:
            raise RuntimeError("unexpected ONNX input contract")
        if "last_hidden_state" not in [o.name for o in self.session.get_outputs()]:
            raise RuntimeError("unexpected ONNX output contract")
        self.runtime = {"onnxruntime": ort.__version__, "numpy": np.__version__,
                        "providers": self.session.get_providers(), "intra_op_threads": 1, "inter_op_threads": 1}
    def encode(self, texts):
        encodings = prepare_encodings(self.tokenizer, texts)
        vectors = []
        for encoding in encodings:
            np = self.np
            values = {"input_ids": encoding.ids, "attention_mask": encoding.attention_mask,
                      "token_type_ids": encoding.type_ids}
            feed = {name: np.asarray([values[name]], dtype=np.int64) for name in self.input_names}
            hidden = self.session.run(["last_hidden_state"], feed)[0]
            if hidden.shape != (1, len(encoding.ids), 384):
                raise RuntimeError("unexpected embedding shape")
            mask = np.asarray(encoding.attention_mask, dtype=np.float32)[None, :, None]
            vector = (hidden * mask).sum(axis=1)[0] / mask.sum()
            norm = float(np.linalg.norm(vector))
            if not np.isfinite(vector).all() or not 0 < norm < float("inf"):
                raise RuntimeError("invalid embedding")
            vectors.append((vector / norm).astype(np.float32).tolist())
        return vectors
