"""Production inference contract, independent of model downloads."""
import importlib
import io
import json
import unittest


class Encoder:
    def encode(self, texts):
        return [[1.0] + [0.0] * 383 for _ in texts]


class AppTests(unittest.TestCase):
    def setUp(self):
        try:
            self.module = importlib.import_module('microservices.the_monkeys_embeddings.app')
        except ModuleNotFoundError:
            self.module = None
        self.assertIsNotNone(self.module, 'production model service is missing')
        self.app = self.module.create_app(Encoder(), 'monkeys-topic-minilm-v1')

    def request(self, method='GET', path='/healthz', body=b'', **overrides):
        environ = {'REQUEST_METHOD': method, 'PATH_INFO': path, 'QUERY_STRING': '',
                   'CONTENT_LENGTH': str(len(body)), 'CONTENT_TYPE': 'application/json',
                   'wsgi.input': io.BytesIO(body)}
        environ.update(overrides)
        status = []
        response = b''.join(self.app(environ, lambda value, headers: status.append(value)))
        return int(status[0].split()[0]), json.loads(response)

    def test_readiness_and_exact_model_metadata(self):
        self.assertEqual(self.request()[0], 200)
        code, data = self.request(path='/_inference/text_embedding/monkeys-topic-minilm-v1')
        self.assertEqual(code, 200)
        endpoint = data['endpoints'][0]
        self.assertEqual(endpoint['inference_id'], 'monkeys-topic-minilm-v1')
        self.assertEqual(endpoint['service_settings']['dimensions'], 384)
        self.assertEqual(endpoint['service_settings']['model_id'], self.module.MODEL_ID)

    def test_valid_inference(self):
        code, data = self.request('POST', '/_inference/text_embedding/monkeys-topic-minilm-v1', b'{"input":["A neural model learns."]}')
        self.assertEqual(code, 200)
        self.assertEqual(len(data['text_embedding'][0]['embedding']), 384)

    def test_bounded_invalid_requests(self):
        path = '/_inference/text_embedding/monkeys-topic-minilm-v1'
        for raw, expected in [(b'{"input":["a"],"input":["b"]}', 400),
                              (b'{"input":[]}', 422),
                              (b'{"input":["a"],"extra":true}', 422),
                              (b' ' * (256 * 1024 + 1), 413)]:
            with self.subTest(expected=expected):
                self.assertEqual(self.request('POST', path, raw)[0], expected)
        self.assertEqual(self.request('POST', path, b'{}', CONTENT_LENGTH='-1')[0], 400)
        self.assertEqual(self.request('POST', path, b'{}', CONTENT_TYPE='text/plain')[0], 415)
        self.assertEqual(self.request(path='/missing')[0], 404)
        self.assertEqual(self.request('DELETE', path)[0], 405)

    def test_failed_encoder_does_not_expose_input(self):
        class Broken:
            def encode(self, texts):
                raise RuntimeError('PRIVATE_INPUT')
        self.app = self.module.create_app(Broken(), 'monkeys-topic-minilm-v1')
        code, data = self.request('POST', '/_inference/text_embedding/monkeys-topic-minilm-v1', b'{"input":["PRIVATE_INPUT"]}')
        self.assertEqual(code, 503)
        self.assertNotIn('PRIVATE_INPUT', json.dumps(data))

    def test_model_failure_marks_unready_and_health_probe_can_recover(self):
        class Recoverable:
            broken = True
            def encode(self, texts):
                if self.broken:
                    raise RuntimeError('unavailable')
                return Encoder().encode(texts)
        encoder = Recoverable()
        self.app = self.module.create_app(encoder, 'monkeys-topic-minilm-v1')
        path = '/_inference/text_embedding/monkeys-topic-minilm-v1'
        self.assertEqual(self.request('POST', path, b'{"input":["A neural model learns."]}')[0], 503)
        self.assertEqual(self.request()[0], 503)
        encoder.broken = False
        self.assertEqual(self.request()[0], 200)

    def test_invalid_vectors_mark_unready_but_bad_client_input_does_not(self):
        class Invalid:
            def encode(self, texts):
                return [[float('nan')] * 384 for _ in texts]
        path = '/_inference/text_embedding/monkeys-topic-minilm-v1'
        self.assertEqual(self.request('POST', path, b'{"input":[]}')[0], 422)
        self.assertEqual(self.request()[0], 200)
        self.app = self.module.create_app(Invalid(), 'monkeys-topic-minilm-v1')
        self.assertEqual(self.request('POST', path, b'{"input":["valid input"]}')[0], 503)
        self.assertEqual(self.request()[0], 503)


if __name__ == '__main__':
    unittest.main()
