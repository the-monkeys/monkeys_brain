"""Private bounded inference service; model files are verified before listening."""
import argparse
from http import HTTPStatus
import json
import math
from pathlib import Path
import re
import sys

from common.topicembeddings.model import (
    MAX_BODY, MODEL_ID, PREPROCESSING, ONNXEncoder, RequestError, parse_request,
)


def valid_vectors(vectors, count):
    return (isinstance(vectors, list) and len(vectors) == count
            and all(isinstance(v, list) and len(v) == 384
                    and all(isinstance(n, (int, float)) and not isinstance(n, bool)
                            and math.isfinite(n) for n in v)
                    and 0 < sum(n * n for n in v) < float('inf') for v in vectors))


def create_app(encoder, endpoint_id):
    if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_-]{0,127}', endpoint_id):
        raise ValueError('invalid endpoint ID')
    endpoint_path = '/_inference/text_embedding/' + endpoint_id
    metadata = {'endpoints': [{'inference_id': endpoint_id,
                 'task_type': 'text_embedding', 'service': 'monkeys-onnx',
                 'service_settings': {'model_id': MODEL_ID, 'dimensions': 384,
                     'preprocessing': PREPROCESSING, 'max_input_tokens': 256}}]}
    state = {'ready': True}

    def app(environ, start_response):
        status, data = 200, None
        try:
            path = environ.get('PATH_INFO', '')
            method = environ.get('REQUEST_METHOD', '')
            if environ.get('QUERY_STRING') or path not in ('/healthz', endpoint_path):
                raise RequestError(404, 'not_found')
            if method not in ('GET', 'POST') or (path == '/healthz' and method != 'GET'):
                raise RequestError(405, 'method_not_allowed')
            if method == 'GET':
                if path == '/healthz' and not state['ready']:
                    try:
                        probe = encoder.encode(['A neural model learns from examples.'])
                        if not valid_vectors(probe, 1):
                            raise RuntimeError('invalid recovery result')
                    except Exception:
                        raise RuntimeError('model recovery probe failed') from None
                    state['ready'] = True
                data = {'ready': True, 'model_id': MODEL_ID} if path == '/healthz' else metadata
            else:
                length = environ.get('CONTENT_LENGTH', '')
                if (not isinstance(length, str) or not length.isascii()
                        or not length.isdigit() or len(length) > 12
                        or environ.get('HTTP_TRANSFER_ENCODING')):
                    raise RequestError(400, 'invalid_body_length')
                length = int(length)
                if length > MAX_BODY:
                    raise RequestError(413, 'request_too_large')
                if environ.get('CONTENT_TYPE', '').split(';')[0].strip().lower() != 'application/json':
                    raise RequestError(415, 'json_required')
                raw = environ['wsgi.input'].read(length)
                if len(raw) != length:
                    raise RequestError(400, 'incomplete_body')
                texts = parse_request(raw)
                vectors = encoder.encode(texts)
                if not valid_vectors(vectors, len(texts)):
                    raise RuntimeError('invalid encoder result')
                state['ready'] = True
                data = {'model_id': MODEL_ID,
                        'text_embedding': [{'embedding': v} for v in vectors]}
        except RequestError as exc:
            status, data = exc.status, {'error': exc.reason}
        except Exception:
            state['ready'] = False
            status, data = 503, {'error': 'inference_unavailable'}
        raw = json.dumps(data, allow_nan=False, separators=(',', ':')).encode('utf-8')
        headers = [('Content-Type', 'application/json'), ('Content-Length', str(len(raw))),
                   ('Cache-Control', 'no-store'), ('X-Content-Type-Options', 'nosniff')]
        if status == 405:
            headers.append(('Allow', 'GET' if path == '/healthz' else 'GET, POST'))
        start_response(f'{status} {HTTPStatus(status).phrase}', headers)
        return [raw]
    return app


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--cache', type=Path, default=Path('/models'))
    parser.add_argument('--endpoint', default='monkeys-topic-minilm-v1')
    parser.add_argument('--port', type=int, default=19259)
    args = parser.parse_args()
    if not 1024 <= args.port <= 65535:
        parser.error('choose an unprivileged port')
    try:
        encoder = ONNXEncoder(args.cache)
        if not valid_vectors(encoder.encode(['A neural model learns from examples.']), 1):
            raise RuntimeError('startup inference failed')
        app = create_app(encoder, args.endpoint)
    except Exception:
        print('model startup validation failed', file=sys.stderr, flush=True)
        return 2
    from waitress import serve
    print('model ready; request text is not logged', flush=True)
    serve(app, host='0.0.0.0', port=args.port, threads=1,
          connection_limit=16, backlog=16, channel_timeout=5, cleanup_interval=1,
          max_request_body_size=MAX_BODY, max_request_header_size=8192,
          inbuf_overflow=MAX_BODY + 1, outbuf_overflow=1024 * 1024,
          log_socket_errors=False, expose_tracebacks=False, ident='')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
