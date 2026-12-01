import importlib.util
import json
from pathlib import Path
import threading
import unittest
import urllib.request
import urllib.error

try:
    import server
except ModuleNotFoundError:
    server = None

class FakeEncoding:
    def __init__(self, n):
        self.ids = [1] * n
        self.attention_mask = [1] * n
        self.type_ids = [0] * n

class FakeTokenizer:
    def __init__(self, n=4):
        self.n, self.seen = n, []
    def encode(self, text, add_special_tokens=True):
        self.seen.append(text)
        return FakeEncoding(self.n)

class FakeEncoder:
    def __init__(self):
        self.calls = 0
    def encode(self, texts):
        self.calls += 1
        return [[1.0] + [0.0] * 383 for _ in texts]

class ContractTests(unittest.TestCase):
    def setUp(self):
        self.assertIsNotNone(server, "bounded offline model helper is missing")
    def test_strict_json_and_limits(self):
        for raw, status in [
            (b'{"input":["a"],"input":["b"]}', 400),
            (b'{"input":["a"],"extra":1}', 422),
            (b'{"input":"a"}', 422),
            (b'{"input":[]}', 422),
            (b'{"input":[null]}', 422),
            (b'{"input":["\\ud800"]}', 422),
            (b'{"input":[" "]}', 422),
            (b'{"input":["a"]} {}', 400),
            (b'{"input":[NaN]}', 400),
            (b'\xff', 400),
            (json.dumps({"input": ["a"] * 17}).encode(), 422),
            (json.dumps({"input": ["a" * 8193]}).encode(), 413),
            (b" " * (256 * 1024 + 1), 413),
        ]:
            with self.subTest(raw=raw[:40]):
                with self.assertRaises(server.RequestError) as caught:
                    server.parse_request(raw)
                self.assertEqual(caught.exception.status, status)
        self.assertEqual(server.parse_request(b'{"input":["Hindi \\u0939"],"input_type":"ingest"}'), ["Hindi ह"])
    def test_plain_input_and_256_token_boundary_without_truncation(self):
        tok = FakeTokenizer(256)
        result = server.prepare_encodings(tok, ["definition", "example"])
        self.assertEqual(len(result), 2)
        self.assertEqual(tok.seen, ["definition", "example"])
        with self.assertRaises(server.RequestError) as caught:
            server.prepare_encodings(FakeTokenizer(257), ["too long"])
        self.assertEqual(caught.exception.status, 413)
    def test_memory_guard_stops_only_helper_at_limit(self):
        exits = []
        guard = server.MemoryGuard(None, sample=lambda: server.MEMORY_LIMIT + 1, terminate=exits.append)
        guard.check()
        self.assertEqual(exits, [75])
    def test_loopback_http_metadata_and_sanitized_failures(self):
        encoder = FakeEncoder()
        httpd = server.make_server(0, encoder)
        self.assertEqual(httpd.server_address[0], "127.0.0.1")
        worker = threading.Thread(target=httpd.serve_forever, daemon=True)
        worker.start()
        base = "http://127.0.0.1:" + str(httpd.server_port) + server.ENDPOINT
        try:
            with urllib.request.urlopen(base, timeout=3) as reply:
                metadata = json.load(reply)["endpoints"][0]
            self.assertEqual(metadata["service"], "monkeys-local-onnx")
            self.assertEqual(metadata["service_settings"]["dimensions"], 384)
            self.assertIn(server.REVISION, metadata["service_settings"]["model_id"])
            request = urllib.request.Request(base, data=b'{"input":["unit fixture"]}', headers={"Content-Type": "application/json"})
            with urllib.request.urlopen(request, timeout=3) as reply:
                self.assertEqual(len(json.load(reply)["text_embedding"][0]["embedding"]), 384)
            request = urllib.request.Request(base, data=b'{"input":["DO_NOT_LOG"],"secret":true}', headers={"Content-Type": "application/json"})
            with self.assertRaises(urllib.error.HTTPError) as caught:
                urllib.request.urlopen(request, timeout=3)
            self.assertEqual(caught.exception.code, 422)
            self.assertNotIn("DO_NOT_LOG", caught.exception.read().decode())
            self.assertEqual(encoder.calls, 1)
        finally:
            httpd.shutdown()
            httpd.server_close()
            worker.join(3)


    def test_telemetry_lock_cannot_disable_memory_enforcement(self):
        from unittest.mock import patch
        import tempfile
        exits = []
        server.LOCAL.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=server.LOCAL) as folder:
            guard = server.MemoryGuard(Path(folder) / "state.json", sample=lambda: server.MEMORY_LIMIT + 1, terminate=exits.append)
            with patch("server.os.replace", side_effect=PermissionError("locked telemetry")):
                guard.check()
            self.assertEqual(exits, [75])


    def test_actual_encoder_mean_pooling_ignores_padding_and_l2_normalizes(self):
        import numpy as np
        encoder = server.ONNXEncoder.__new__(server.ONNXEncoder)
        encoder.np = np
        encoder.input_names = ["input_ids", "attention_mask"]
        encoding = FakeEncoding(3)
        encoding.attention_mask = [1, 1, 0]
        encoder.tokenizer = FakeTokenizer()
        encoder.tokenizer.encode = lambda *args, **kwargs: encoding
        hidden = np.zeros((1, 3, 384), dtype=np.float32)
        hidden[0, 0, 0] = 6
        hidden[0, 1, 1] = 8
        hidden[0, 2, :] = 999  # Must not contaminate the masked mean.
        class Session:
            calls = 0
            def run(self, names, feed):
                self.calls += 1
                return [hidden]
        encoder.session = Session()
        result = encoder.encode(["plain example"])[0]
        self.assertAlmostEqual(result[0], 0.6, places=6)
        self.assertAlmostEqual(result[1], 0.8, places=6)
        self.assertTrue(all(value == 0 for value in result[2:]))
        self.assertEqual(encoder.session.calls, 1)
        def mixed_lengths(text, **kwargs):
            return FakeEncoding(257 if "oversized" in text else 3)
        encoder.tokenizer.encode = mixed_lengths
        with self.assertRaises(server.RequestError):
            encoder.encode(["valid first example", "oversized later example"])
        self.assertEqual(encoder.session.calls, 1, "invalid later item caused partial inference")

if __name__ == "__main__":
    unittest.main()
