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

ROOT = Path(__file__).resolve().parents[2]
LOCAL = ROOT / "local/semantic-topic-model-20261130"
MEMORY_LIMIT = 256 * 1024 * 1024
sys.path.insert(0, str(ROOT))
from common.topicembeddings.model import (  # shared production/local encoder
    REPOSITORY, REVISION, PREPROCESSING, MODEL_ID, ENDPOINT, MAX_BODY,
    RequestError, unique_object, parse_request, prepare_encodings,
    verify_assets, ONNXEncoder,
)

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
