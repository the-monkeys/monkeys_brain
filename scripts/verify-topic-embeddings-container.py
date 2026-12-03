"""Verify the real model in a disposable, network-isolated container."""
import argparse
import json
import subprocess
import time
import uuid


def docker(*args):
    result = subprocess.run(['docker', *args], capture_output=True, check=True)
    output = result.stdout + result.stderr if args and args[0] == 'logs' else result.stdout
    return output.decode('utf-8')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--image', required=True)
    args = parser.parse_args()
    name = 'monkeys-model-verify-' + uuid.uuid4().hex[:12]
    owner = uuid.uuid4().hex
    container = None
    try:
        container = docker('run', '-d', '--name', name,
            '--label', 'com.monkeys.model-verification=' + owner,
            '--network', 'none', '--read-only', '--cpus', '1', '--memory', '256m',
            '--memory-swap', '256m', '--pids-limit', '64', '--cap-drop', 'ALL',
            '--security-opt', 'no-new-privileges:true',
            '--tmpfs', '/tmp:rw,noexec,nosuid,size=8m', args.image).strip()
        deadline = time.monotonic() + 90
        while time.monotonic() < deadline:
            result = subprocess.run(['docker', 'exec', container, 'python', '-c',
                "import urllib.request; urllib.request.urlopen('http://127.0.0.1:19259/healthz', timeout=3).read()"], capture_output=True)
            if result.returncode == 0:
                break
            state = json.loads(docker('inspect', container))[0]['State']
            if not state['Running']:
                raise RuntimeError('model exited before readiness; inspect scoped container')
            time.sleep(1)
        else:
            raise RuntimeError('model readiness timeout')
        probe = r'''
import json, math, urllib.request, urllib.error, time
base='http://127.0.0.1:19259/_inference/text_embedding/monkeys-topic-minilm-v1'
with urllib.request.urlopen(base, timeout=5) as response:
    endpoint=json.load(response)['endpoints'][0]
assert endpoint['inference_id']=='monkeys-topic-minilm-v1'
assert endpoint['service_settings']['dimensions']==384
from common.topicembeddings.model import MODEL_ID, REVISION
assert endpoint['service_settings']['model_id']==MODEL_ID
def post(raw):
    req=urllib.request.Request(base,data=raw,headers={'Content-Type':'application/json'})
    try:
        with urllib.request.urlopen(req,timeout=10) as response:
            return response.status,json.load(response)
    except urllib.error.HTTPError as error:
        return error.code,json.loads(error.read())
texts=['A neural network model learns from training data.',
       'A fashion model walks on the runway wearing designer clothes.',
       'Training neural networks with machine learning data.',
       'Fashion designers present clothing on a runway.']
code,data=post(json.dumps({'input':texts}).encode())
assert code==200 and data['model_id']==MODEL_ID
vectors=[item['embedding'] for item in data['text_embedding']]
assert len(vectors)==4
for vector in vectors:
    assert len(vector)==384 and all(math.isfinite(n) for n in vector)
    assert abs(math.sqrt(sum(n*n for n in vector))-1)<1e-5
dot=lambda a,b:sum(x*y for x,y in zip(a,b))
assert dot(vectors[2],vectors[0])>dot(vectors[2],vectors[1])
assert dot(vectors[3],vectors[1])>dot(vectors[3],vectors[0])
for raw,expected in [(b'{"input":["a"],"input":["b"]}',400),
                     (b'{"input":[]}',422),
                     (b'{"input":["DO_NOT_LOG_MODEL_INPUT"],"extra":true}',422),
                     (json.dumps({'input':['word '*300]}).encode(),413)]:
    assert post(raw)[0]==expected
started=time.monotonic()
code,worst=post(json.dumps({'input':['word '*254]*16}).encode())
assert code==200 and len(worst['text_embedding'])==16
assert post(json.dumps({'input':['word '*255]}).encode())[0]==413
worst_ms=round((time.monotonic()-started)*1000,2)
import os
assert os.getuid()==1001
assert os.environ['HF_HUB_OFFLINE']=='1'
from pathlib import Path
import tempfile, shutil
from common.topicembeddings.model import verify_assets
cache=Path(tempfile.mkdtemp())
try:
    lock=json.loads(Path('/app/tools/local-topic-embeddings/model.lock.json').read_text())
    for asset in lock['files']:
        target=cache/asset['path']
        target.parent.mkdir(parents=True,exist_ok=True)
        target.symlink_to(Path('/models')/asset['path'])
    bad=cache/'config.json'
    bad.unlink()
    bad.write_text('{}')
    try:
        verify_assets(cache)
    except RuntimeError:
        pass
    else:
        raise AssertionError('tampered asset accepted')
finally:
    shutil.rmtree(cache)
peak=next(line.strip() for line in Path('/proc/1/status').read_text().splitlines() if line.startswith('VmHWM:'))
print(json.dumps({'inference':True,'dimensions':384,'finite_unit_vectors':True,
                  'two_clear_meanings':True,'invalid_input_rejections':True,'uid':os.getuid(),
                  'maximum_valid_batch_ms':worst_ms,'peak_process_memory':peak,
                  'asset_tamper_rejected':True}))
'''
        results = json.loads(docker('exec', container, 'python', '-c', probe))
        if 'DO_NOT_LOG_MODEL_INPUT' in docker('logs', container):
            raise RuntimeError('input appeared in service logs')
        info = json.loads(docker('inspect', container))[0]
        assert info['HostConfig']['NetworkMode'] == 'none'
        assert info['HostConfig']['ReadonlyRootfs'] is True
        assert not info['HostConfig']['PortBindings']
        image = json.loads(docker('image', 'inspect', args.image))[0]
        stats = json.loads(docker('stats', '--no-stream', '--format', '{{json .}}', container))
        print(json.dumps({'passed': True, 'checks': results,
                          'image_bytes': image['Size'], 'memory_observation': stats['MemUsage'],
                          'memory_limit_bytes': info['HostConfig']['Memory'],
                          'network': 'none', 'published_ports': False}))
    finally:
        if container:
            info = json.loads(docker('inspect', container))[0]
            if info['Config']['Labels'].get('com.monkeys.model-verification') != owner:
                raise RuntimeError('cleanup ownership mismatch')
            docker('rm', '-f', container)


if __name__ == '__main__':
    main()
