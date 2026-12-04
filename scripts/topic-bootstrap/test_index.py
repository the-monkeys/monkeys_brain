import contextlib, copy, io, json, os, urllib.error, urllib.request
from pathlib import Path
from unittest.mock import patch
root = Path(__file__).resolve().parent
code = (root / 'index.py').read_text()
import subprocess
model_id = 'sentence-transformers/all-MiniLM-L6-v2@1110a243fdf4706b3f48f1d95db1a4f5529b4d41+onnx-quint8-avx2-mean-l2-max256-plain-v1'
env = os.environ.copy()
env.update(TOPIC_SENSES_CONFIG_MODE='environment', TOPIC_SEMANTICS_INDEX='monkeys-topic-definitions-minilm-v1', TOPIC_SEMANTICS_MODEL_ID=model_id, TOPIC_SEMANTICS_DIMENSIONS='384')
result = subprocess.run(['go', 'run', './microservices/the_monkeys_blog/cmd/topic-senses', '--mapping', '--replicas', '0'], cwd=root.parents[1], env=env, capture_output=True, text=True, timeout=180)
assert result.returncode == 0, 'Existing Go mapping command failed'
mapping = json.loads(result.stdout)
name = next(iter(mapping['aliases']))
model_id = mapping['mappings']['_meta']['model_id']
dims = mapping['mappings']['_meta']['dimensions']

def run(case):
    current = None if case in ('create', 'orphan', 'create-timeout', 'late-alias', 'creation-conflict') else copy.deepcopy(mapping['mappings'])
    if case == 'extra-meta':
        current['_meta']['operator_note'] = 'Preserved'
    if case == 'wrong-model':
        current['_meta']['model_id'] = 'different-model'
    calls = []
    created = []

    class Opener:

        def open(self, req, timeout=15):
            nonlocal current
            calls.append((req.method, req.full_url))
            url = req.full_url
            if url.startswith('http://es:9200/_inference/') and req.method == 'GET':
                value = {'endpoints': [{'inference_id': 'monkeys-topic-minilm-v1', 'task_type': 'text_embedding', 'service': 'elasticsearch', 'service_settings': {'model_id': model_id, 'dimensions': dims}}]}
                if case == 'native-wrong-endpoint':
                    value['endpoints'][0]['inference_id'] = 'wrong-endpoint'
                if case == 'native-wrong-dimensions':
                    value['endpoints'][0]['service_settings']['dimensions'] = dims + 1
            elif url == 'http://model:19259/healthz':
                value = {'ready': True, 'model_id': model_id}
            elif '/_inference/' in url:
                assert req.method == 'POST'
                assert json.loads(req.data)['input'][0].startswith('Protecting computer systems')
                value = {'model_id': model_id, 'text_embedding': [{'embedding': [1.0] + [0.0] * (dims - 1)}]}
                if case == 'native':
                    value.pop('model_id')
            elif '/_cluster/health?' in url:
                if case == 'unrelated-red':
                    raise urllib.error.HTTPError(url,408,'unrelated shards recovering',{},None)
                value = {'status': 'yellow', 'timed_out': False}
            elif '/_cluster/health/'+name+'?' in url:
                value = {'status': 'yellow', 'timed_out': False}
            elif req.method == 'PUT':
                assert case in ('create', 'create-timeout', 'creation-conflict'), 'Unexpected mutation of existing index'
                assert url == 'http://es:9200/' + name + '-000001'
                payload = json.loads(req.data)
                assert payload == mapping, 'Python mapping differs from shipped Go mapping'
                if case == 'creation-conflict':
                    current = payload['mappings']
                    raise urllib.error.HTTPError(url,400,'already exists',{},io.BytesIO(b'{"error":{"type":"resource_already_exists_exception"}}'))
                created.append(payload)
                current = payload['mappings']
                if case == 'create-timeout':
                    raise TimeoutError('Creation completed but response was lost')
                value = {'acknowledged': True}
            elif url.endswith('/_alias/' + name):
                if case == 'no-alias':
                    raise urllib.error.HTTPError(url, 404, 'missing', {}, None)
                value = {name + '-000001': {'aliases': {name: {'is_write_index': True}}}}
            elif url.endswith('/' + name + '-000001/_mapping'):
                if case == 'late-alias':
                    current = copy.deepcopy(mapping['mappings'])
                value = None if case in ('create', 'create-timeout', 'creation-conflict') and not created else {name + '-000001': {'mappings': mapping['mappings']}}
            elif url.endswith('/' + name + '/_mapping'):
                value = None if current is None else {name + '-000001': {'mappings': current}}
            else:
                raise AssertionError('Unexpected endpoint')
            if value is None:
                raise urllib.error.HTTPError(url, 404, 'missing', {}, None)
            return io.BytesIO(json.dumps(value).encode())
    env = {'SEMANTICS_ENABLED': 'false' if case == 'disabled' else 'true', 'ES_URL': 'http://es:9200', 'MODEL_URL': '' if case.startswith('native') else 'http://model:19259', 'INDEX_NAME': name, 'MODEL_ID': model_id, 'DIMENSIONS': str(dims), 'ENDPOINT_ID': 'monkeys-topic-minilm-v1'}
    failure = None
    with patch.dict(os.environ, env, clear=True), patch.object(urllib.request, 'build_opener', return_value=Opener()), contextlib.redirect_stdout(io.StringIO()):
        try:
            exec(compile(code, 'index_init.py', 'exec'), {})
        except SystemExit as error:
            assert case == 'disabled' and error.code == 0
        except RuntimeError as error:
            failure = str(error)
    if case in ('wrong-model', 'no-alias', 'orphan', 'native-wrong-endpoint', 'native-wrong-dimensions'):
        assert failure is not None and (not created)
    else:
        assert failure is None
    if case == 'disabled':
        assert not calls
    if case in ('create', 'create-timeout'):
        assert len(created) == 1
    if case not in ('disabled', 'create', 'create-timeout'):
        assert not created
import unittest

class IndexBootstrap(unittest.TestCase):

    def test_existing_and_new_index_contracts(self):
        for case in ('create', 'existing', 'extra-meta', 'wrong-model', 'no-alias', 'orphan', 'disabled', 'native', 'native-wrong-endpoint', 'native-wrong-dimensions', 'unrelated-red', 'create-timeout', 'late-alias', 'creation-conflict'):
            with self.subTest(case=case):
                run(case)
if __name__ == '__main__':
    unittest.main()
