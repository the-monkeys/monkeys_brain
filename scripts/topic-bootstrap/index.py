"""One-shot semantic prerequisites; never loads a model or writes articles."""
import base64
import json
import math
import os
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
if os.environ.get('SEMANTICS_ENABLED', 'false').lower() not in ('true', 't', '1'):
    print('Semantic index bootstrap disabled', flush=True)
    sys.exit(0)

class BootstrapUnavailable(RuntimeError):
    pass


class NoRedirect(urllib.request.HTTPRedirectHandler):

    def redirect_request(self, *args, **kwargs):
        return None
opener = urllib.request.build_opener(NoRedirect)
es = os.environ['ES_URL'].rstrip('/')
model = os.environ.get('MODEL_URL', '').rstrip('/')
native_inference = not model
model = model or es
name = os.environ['INDEX_NAME']
model_id = os.environ['MODEL_ID']
dims = int(os.environ['DIMENSIONS'])
if not re.fullmatch('[a-z0-9][a-z0-9_-]{0,126}', name) or name.startswith('the_monkeys_blogs'):
    raise RuntimeError('A dedicated definition index is required')
for base in (es, model):
    u = urllib.parse.urlsplit(base)
    if u.scheme not in ('http', 'https') or not u.netloc or u.username or u.query or u.fragment:
        raise RuntimeError('Invalid configured service URL')

def request(base, path, method='GET', data=None, timeout=15):
    headers = {'Content-Type': 'application/json'}
    if base == es and os.environ.get('ES_USER'):
        token = (os.environ['ES_USER'] + ':' + os.environ.get('ES_PASSWORD', '')).encode()
        headers['Authorization'] = 'Basic ' + base64.b64encode(token).decode()
    req = urllib.request.Request(
        base + path, method=method, headers=headers,
        data=None if data is None else json.dumps(data).encode(),
    )
    try:
        with opener.open(req, timeout=timeout) as response:
            raw = response.read((1 << 20) + 1)
            if len(raw) > 1 << 20:
                raise RuntimeError('Bootstrap response too large')
            return json.loads(raw)
    except urllib.error.HTTPError as error:
        if error.code == 404 and method == 'GET':
            return None
        if error.code == 400:
            try:
                details = json.loads(error.read(65536))
            except (ValueError, OSError):
                details = {}
            if details.get('error', {}).get('type') == 'resource_already_exists_exception':
                raise BootstrapUnavailable('Index creation completed concurrently; revalidating') from None
        failure = BootstrapUnavailable if error.code in (408, 429, 500, 502, 503, 504) else RuntimeError
        raise failure('Bootstrap HTTP failure: ' + str(error.code)) from None
    except (urllib.error.URLError, TimeoutError, ConnectionError):
        raise BootstrapUnavailable('Bootstrap service connection unavailable') from None
endpoint = urllib.parse.quote(os.environ['ENDPOINT_ID'], safe='')
if native_inference:
    metadata = request(es, '/_inference/text_embedding/' + endpoint)
    endpoints = metadata.get('endpoints', []) if metadata else []
    if len(endpoints) != 1 or endpoints[0].get('service_settings', {}).get('model_id') != model_id:
        raise RuntimeError('Pinned native inference model identity mismatch')
    native = endpoints[0]
    settings = native.get('service_settings', {})
    if (native.get('inference_id') != os.environ['ENDPOINT_ID']
            or native.get('task_type') != 'text_embedding' or not native.get('service')
            or any(settings.get(key, dims) != dims for key in ('dimensions', 'embedding_size'))):
        raise RuntimeError('Native inference endpoint metadata mismatch')
else:
    deadline = time.monotonic() + 120
    while True:
        try:
            health = request(model, '/healthz', timeout=5)
        except RuntimeError:
            health = None
        if health and health.get('ready'):
            break
        if time.monotonic() >= deadline:
            raise RuntimeError('Pinned model readiness timed out')
        time.sleep(2)
    if health.get('model_id') != model_id:
        raise RuntimeError('Pinned model identity mismatch')
probe = request(model, '/_inference/text_embedding/' + endpoint, 'POST', {
    'input': ['Protecting computer systems, networks, applications and data from '
              'unauthorised access, vulnerabilities, malicious attacks and other '
              'digital security threats.'],
})
vectors = probe.get('text_embedding', []) if probe else []
v = vectors[0].get('embedding', []) if len(vectors) == 1 else []
valid_vector = (
    len(v) == dims
    and all(isinstance(x, (int, float)) and not isinstance(x, bool) and math.isfinite(x) for x in v)
    and sum(x * x for x in v) > 0
)
if (not probe or not valid_vector
        or probe.get('model_id', model_id if native_inference else None) != model_id):
    raise RuntimeError('Pinned model inference failed')
properties = {key: {'type': 'keyword', 'ignore_above': 512} for key in (
    'id', 'document_id', 'slug', 'category', 'taxonomy_version', 'model_id',
)}
properties.update(
    topic_id={'type': 'long'}, revision={'type': 'long'},
    label={'type': 'keyword', 'index': False, 'doc_values': False},
    definition={'type': 'text', 'index': False},
    vector={'type': 'dense_vector', 'dims': dims, 'index': True,
            'similarity': 'cosine', 'index_options': {'type': 'hnsw'}},
)
expected = {
    'dynamic': 'strict', 'properties': properties,
    '_meta': {'model_id': model_id, 'dimensions': dims, 'mapping_version': 1},
}
def ensure_index():
    mapping = request(es, '/' + name + '/_mapping')
    if mapping is None:
        backing = name + '-000001'
        if request(es, '/' + backing + '/_mapping') is not None:
            mapping = request(es, '/' + name + '/_mapping')
            if mapping is None:
                raise RuntimeError('Backing index exists without its configured alias')
        else:
            result = request(es, '/' + backing, 'PUT', {
                'settings': {'number_of_shards': 1, 'number_of_replicas': 0},
                'aliases': {name: {'is_write_index': True}}, 'mappings': expected,
            }, timeout=65)
            if not result or not result.get('acknowledged'):
                raise BootstrapUnavailable('Definition index creation not acknowledged')
            mapping = request(es, '/' + name + '/_mapping')
    if not isinstance(mapping, dict) or len(mapping) != 1:
        raise RuntimeError('Definition alias must resolve to one index')
    current = next(iter(mapping.values())).get('mappings', {})
    if (current.get('dynamic') != 'strict'
            or any(current.get('_meta', {}).get(k) != v for k, v in expected['_meta'].items())):
        raise RuntimeError('Existing definition index model or mapping mismatch')
    for (key, rule) in properties.items():
        actual = current.get('properties', {}).get(key, {})
        if actual.get('type') != rule['type']:
            raise RuntimeError('Existing definition field type mismatch: ' + key)
        if key in ('document_id', 'topic_id', 'model_id') and actual.get('index') is False:
            raise RuntimeError('Existing definition field is not searchable: ' + key)
    vector = current.get('properties', {}).get('vector', {})
    if (vector.get('dims') != dims or vector.get('similarity') != 'cosine'
            or vector.get('index') is not True
            or vector.get('index_options', {}).get('type') != 'hnsw'):
        raise RuntimeError('Existing definition vector mapping mismatch')
    aliases = request(es, '/_alias/' + name)
    if not aliases or len(aliases) != 1 or next(iter(aliases.values())).get('aliases', {}).get(name, {}).get('is_write_index') is not True:
        raise RuntimeError('Configured definition write alias is missing')
    # Only this definition alias is a startup prerequisite. Unrelated recovering
    # indexes must not prevent an otherwise available feature from starting.
    cluster = request(es, '/_cluster/health/' + name + '?wait_for_status=yellow&wait_for_no_initializing_shards=true&timeout=60s', timeout=65)
    if not cluster or cluster.get('timed_out') or cluster.get('status') not in ('yellow', 'green'):
        raise BootstrapUnavailable('Definition index primary shards are not ready')

# A timed-out create may have committed. Re-read and validate before another write.
for attempt in range(3):
    try:
        ensure_index()
        break
    except BootstrapUnavailable:
        if attempt == 2:
            raise
        time.sleep(2)
print('PASS: pinned model inference, Elasticsearch readiness and definition index', flush=True)
