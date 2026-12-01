"""Local TEST inference facade. Never contacts Elasticsearch or a model provider."""
import os
for _name in ("OMP_NUM_THREADS", "OPENBLAS_NUM_THREADS", "MKL_NUM_THREADS", "NUMEXPR_NUM_THREADS", "RAYON_NUM_THREADS"):
    os.environ[_name] = "1"
os.environ["TOKENIZERS_PARALLELISM"] = "false"
os.environ["HF_HUB_OFFLINE"] = "1"
os.environ["TRANSFORMERS_OFFLINE"] = "1"

import argparse
import hashlib
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
from pathlib import Path
import sys
import threading
import time

REPOSITORY = "sentence-transformers/all-MiniLM-L6-v2"
REVISION = "1110a243fdf4706b3f48f1d95db1a4f5529b4d41"
PREPROCESSING = "onnx-quint8-avx2-mean-l2-max256-plain-v1"
MODEL_ID = REPOSITORY + "@" + REVISION + "+" + PREPROCESSING
ENDPOINT = "/_inference/text_embedding/monkeys-local-e5"
ROOT = Path(__file__).resolve().parents[2]
LOCAL = ROOT / "local/semantic-topic-model-20261130"
MEMORY_LIMIT = 256 * 1024 * 1024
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
    lock = json.loads(Path(__file__).with_name("model.lock.json").read_text("utf-8"))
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

class MemoryGuard:
    def __init__(self, state_path, sample=None, terminate=os._exit):
        if sample is None:
            import psutil
            process = psutil.Process()
            def sample():
                info = process.memory_info()
                return max(info.rss, getattr(info, "private", 0), getattr(info, "peak_wset", 0))
        self.sample, self.terminate = sample, terminate
        self.path = state_path
        self.lock = threading.Lock()
        self.state = {"pid": os.getpid(), "phase": "loading", "model_id": MODEL_ID,
                      "memory_limit_bytes": MEMORY_LIMIT, "peak_memory_bytes": 0}
        self.stopped = threading.Event()
    def record(self, **values):
        with self.lock:
            self.state.update(values)
            if self.path:
                try:
                    self.path.parent.mkdir(parents=True, exist_ok=True)
                    temporary = self.path.with_suffix(".tmp")
                    temporary.write_text(json.dumps(self.state, indent=2), "utf-8")
                    os.replace(temporary, self.path)
                except OSError:
                    # Windows readers can deny replacement briefly. Telemetry is
                    # best effort; enforcing the memory limit never depends on it.
                    pass
    def check(self):
        try:
            used = self.sample()
        except Exception:
            self.record(phase="memory_monitor_unavailable")
            self.terminate(75)
            return
        self.record(peak_memory_bytes=max(self.state["peak_memory_bytes"], used), sampled_at=time.time())
        if used > MEMORY_LIMIT:
            self.record(phase="memory_limit_exceeded")
            self.terminate(75)
    def start(self):
        def monitor():
            while not self.stopped.wait(0.1):
                self.check()
        threading.Thread(target=monitor, name="own-memory-guard", daemon=True).start()

def windows_memory_job():
    """Hard private-commit cap in addition to the sampled RSS/private watchdog."""
    if os.name != "nt":
        return None
    import ctypes as c
    class Basic(c.Structure):
        _fields_ = [("process_time", c.c_int64), ("job_time", c.c_int64), ("flags", c.c_uint32),
                    ("minimum", c.c_size_t), ("maximum", c.c_size_t), ("active", c.c_uint32),
                    ("affinity", c.c_size_t), ("priority", c.c_uint32), ("scheduling", c.c_uint32)]
    class IO(c.Structure):
        _fields_ = [(name, c.c_uint64) for name in ("read", "write", "other", "read_bytes", "write_bytes", "other_bytes")]
    class Extended(c.Structure):
        _fields_ = [("basic", Basic), ("io", IO), ("process_memory", c.c_size_t),
                    ("job_memory", c.c_size_t), ("peak_process", c.c_size_t), ("peak_job", c.c_size_t)]
    kernel = c.WinDLL("kernel32", use_last_error=True)
    kernel.CreateJobObjectW.restype = c.c_void_p
    kernel.CreateJobObjectW.argtypes = [c.c_void_p, c.c_wchar_p]
    kernel.SetInformationJobObject.argtypes = [c.c_void_p, c.c_int, c.c_void_p, c.c_uint32]
    kernel.AssignProcessToJobObject.argtypes = [c.c_void_p, c.c_void_p]
    kernel.GetCurrentProcess.restype = c.c_void_p
    kernel.CloseHandle.argtypes = [c.c_void_p]
    job = kernel.CreateJobObjectW(None, None)
    if not job:
        return None
    info = Extended()
    info.basic.flags = 0x100  # JOB_OBJECT_LIMIT_PROCESS_MEMORY
    info.process_memory = MEMORY_LIMIT
    if not kernel.SetInformationJobObject(job, 9, c.byref(info), c.sizeof(info)) or not kernel.AssignProcessToJobObject(job, kernel.GetCurrentProcess()):
        kernel.CloseHandle(job)
        return None
    return job  # Keep this handle alive for the process lifetime.

def metadata():
    return {"endpoints": [{"inference_id": "monkeys-local-e5", "task_type": "text_embedding",
                           "service": "monkeys-local-onnx", "service_settings": {
                               "model_id": MODEL_ID, "dimensions": 384, "preprocessing": PREPROCESSING, "max_input_tokens": 256}}]}

def make_server(port, encoder, guard=None):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass
        def setup(self):
            super().setup()
            self.connection.settimeout(5)
        def response(self, status, value):
            raw = json.dumps(value, allow_nan=False, separators=(",", ":")).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.send_header("Cache-Control", "no-store")
            self.send_header("Connection", "close")
            self.end_headers()
            self.wfile.write(raw)
            self.close_connection = True
        def send_error(self, code, *_):
            self.response(code, {"error": "request_rejected"})
        def allowed(self):
            if self.path != ENDPOINT:
                self.response(404, {"error": "not_found"})
                return False
            hosts = self.headers.get_all("Host", [])
            if hosts != ["127.0.0.1:" + str(self.server.server_port)]:
                self.response(400, {"error": "invalid_host"})
                return False
            return True
        def do_GET(self):
            if self.allowed():
                self.response(200, metadata())
        def do_POST(self):
            if not self.allowed():
                return
            try:
                lengths = self.headers.get_all("Content-Length", [])
                if len(lengths) != 1 or not lengths[0].isascii() or not lengths[0].isdigit() or self.headers.get("Transfer-Encoding"):
                    raise RequestError(400, "invalid_body_length")
                length = int(lengths[0])
                if length > MAX_BODY:
                    raise RequestError(413, "request_too_large")
                if self.headers.get("Content-Type", "").split(";")[0].strip().lower() != "application/json":
                    raise RequestError(415, "json_required")
                raw = self.rfile.read(length)
                if len(raw) != length:
                    raise RequestError(400, "incomplete_body")
                texts = parse_request(raw)
                started = time.perf_counter()
                vectors = encoder.encode(texts)
                if guard:
                    guard.check()
                    guard.record(last_batch_inputs=len(texts), last_inference_ms=round((time.perf_counter() - started)*1000, 2))
                self.response(200, {"model_id": MODEL_ID, "text_embedding": [{"embedding": v} for v in vectors]})
            except RequestError as exc:
                self.response(exc.status, {"error": exc.reason})
            except Exception:
                self.response(503, {"error": "local_inference_unavailable"})
        def do_OPTIONS(self):
            self.response(405, {"error": "method_not_allowed"})
    class QuietServer(HTTPServer):
        allow_reuse_address = False
        request_queue_size = 4
        def handle_error(self, *_):
            pass
    return QuietServer(("127.0.0.1", port), Handler)

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=19259)
    parser.add_argument("--cache", type=Path, default=LOCAL / "model-en-minilm")
    parser.add_argument("--state", type=Path, default=LOCAL / "artifacts/server-state.json")
    args = parser.parse_args()
    if not 1024 <= args.port <= 65535:
        parser.error("choose an unprivileged local port")
    guard = MemoryGuard(args.state)
    import psutil
    process = psutil.Process()
    affinity = process.cpu_affinity()
    process.cpu_affinity([affinity[0]])
    guard.record(cpu_affinity=[affinity[0]])
    job = windows_memory_job()
    guard.record(job_memory_cap=bool(job))
    guard.start()  # Starts before importing/loading numerical/model libraries.
    try:
        encoder = ONNXEncoder(args.cache)
        httpd = make_server(args.port, encoder, guard)
        guard.record(phase="ready", port=httpd.server_port, host="127.0.0.1",
                     runtime=encoder.runtime, python=sys.version.split()[0], started_at=time.time())
        print(json.dumps({"pid": os.getpid(), "port": httpd.server_port, "model_id": MODEL_ID, "test_only": True}), flush=True)
        httpd.serve_forever()
    except KeyboardInterrupt:
        pass
    except Exception:
        guard.record(phase="startup_failed")
        print("local embedding helper failed; no input text logged", file=sys.stderr)
        return 2
    finally:
        guard.stopped.set()
    return 0

if __name__ == "__main__":
    raise SystemExit(main())
