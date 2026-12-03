"""Start the actual default Compose model service and probe from the blog network."""
import argparse
from collections import Counter
import ipaddress
import json
import os
from pathlib import Path
import subprocess
import textwrap
import uuid

ROOT = Path(__file__).resolve().parents[1]


def command(*args, env=None):
    result = subprocess.run(args, cwd=ROOT, env=env, capture_output=True)
    if result.returncode:
        log = ROOT/'local'/'qa-semantic-container-20261203'/'compose-command-failure.private.log'
        log.parent.mkdir(parents=True, exist_ok=True)
        log.write_bytes(result.stdout+result.stderr)
        # Never include Compose's expanded environment or a credential in errors.
        raise RuntimeError('Compose verification command failed: '+args[0])
    return result.stdout.decode('utf-8')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--image', required=True)
    parser.add_argument('--subnet', help='optional operator-verified unused private test subnet')
    parser.add_argument('--app-subnet', help='optional second unused subnet for the existing application network')
    args = parser.parse_args()
    for value in [args.subnet, args.app_subnet]:
        if value:
            network = ipaddress.ip_network(value)
            if network.version != 4 or not network.is_private or not 24 <= network.prefixlen <= 28:
                parser.error('test subnets must be unused private IPv4 /24 through /28')
    project = 'monkeys-compose-verify-' + uuid.uuid4().hex[:10]
    work = ROOT/'local'/'qa-semantic-container-20261203'/project
    work.mkdir(parents=True, exist_ok=False)
    env_path = work/'.env'
    existing = command('docker','ps','-q','--filter','label=com.docker.compose.service=the_monkeys_embeddings').strip()
    if existing:
        raise RuntimeError('verification refuses to replace an existing model container')
    model_id = 'sentence-transformers/all-MiniLM-L6-v2@1110a243fdf4706b3f48f1d95db1a4f5529b4d41+onnx-quint8-avx2-mean-l2-max256-plain-v1'
    fixture_env = (ROOT/'.env.example').read_text(encoding='utf-8') + '\n' + '\n'.join([
        'TOPIC_EMBEDDINGS_IMAGE='+args.image,'TOPIC_SEMANTICS_ENABLED=true',
        'TOPIC_SEMANTICS_INDEX=monkeys-compose-fixture-definitions',
        'TOPIC_SEMANTICS_MIN_SIMILARITY=0.35','TOPIC_SEMANTICS_MIN_MARGIN=0.08',
        'TOPIC_SEMANTICS_SIGNING_KEY=synthetic-compose-verification-key-not-for-production',
        'TOPIC_SEMANTICS_PUBLIC_API_URL=http://gateway:8081/api/v2',
    ])+'\n'
    env = os.environ.copy()
    env['TOPIC_EMBEDDINGS_IMAGE'] = args.image
    container = None
    try:
        with env_path.open('xb') as stream:
            stream.write(fixture_env.encode('utf-8'))
        workflow = (ROOT/'.github/workflows/build-and-push.yml').read_text(encoding='utf-8')
        generated = workflow.split("cat > docker-compose.registry.yml << 'EOF'\n",1)[1].split('\n          EOF',1)[0]
        registry = work/'registry.generated.yml'
        registry.write_text(textwrap.dedent(generated), encoding='utf-8')
        # Only test image selection and network address allocation differ from root.
        # The root model service, its limits and blog networks remain unchanged.
        override = {'services': {'the_monkeys_blog': {'image': args.image}}}
        if args.subnet:
            override['networks'] = {'topic-model-private': {'ipam': {'config': [{'subnet': args.subnet}]}}}
        if args.app_subnet:
            override.setdefault('networks', {})['monkeys-network'] = {'ipam': {'config': [{'subnet': args.app_subnet}]}}
        test_override = work/'fixture.compose.json'
        test_override.write_text(json.dumps(override), encoding='utf-8')
        base = ['docker','compose','--project-directory',str(work),'-p',project,'--env-file',str(env_path),'-f',str(ROOT/'docker-compose.yml')]
        for files in [[],['-f',str(registry)]]:
            config = json.loads(command(*base,*files,'-f',str(test_override),'config','--format','json', env=env))
            model = config['services']['the_monkeys_embeddings']
            blog = config['services']['the_monkeys_blog']
            assert not model.get('ports') and model['read_only'] and model['user']=='1001:1001'
            assert model['security_opt']==['no-new-privileges:true']
            assert set(blog['networks'])=={'monkeys-network','topic-model-private'}
            assert blog['environment']['TOPIC_SEMANTICS_EMBEDDING_BASE_URL']=='http://the_monkeys_embeddings:19259'
            assert blog['environment']['TOPIC_SEMANTICS_MODEL_ID']==model_id
            assert 'the_monkeys_embeddings' not in blog.get('depends_on',{})
            names=[s['container_name'] for s in config['services'].values() if s.get('container_name')]
            assert not [n for n,c in Counter(names).items() if c>1], 'duplicate service container names'
        dc = [*base,'-f',str(test_override)]
        command(*dc,'up','-d','--no-deps','--no-build','--wait','--wait-timeout','90','the_monkeys_embeddings',env=env)
        container = command(*dc,'ps','-q','the_monkeys_embeddings',env=env).strip()
        info = json.loads(command('docker','inspect',container))[0]
        assert info['Config']['Labels']['com.docker.compose.project']==project
        assert info['Config']['Labels']['com.docker.compose.service']=='the_monkeys_embeddings'
        assert info['State']['Health']['Status']=='healthy'
        probe = """import os,json,math,urllib.request
base=os.environ['TOPIC_SEMANTICS_EMBEDDING_BASE_URL']
endpoint=base+'/_inference/text_embedding/'+os.environ['TOPIC_SEMANTICS_INFERENCE_ENDPOINT']
with urllib.request.urlopen(endpoint,timeout=5) as r: metadata=json.load(r)
assert metadata['endpoints'][0]['service_settings']['model_id']==os.environ['TOPIC_SEMANTICS_MODEL_ID']
req=urllib.request.Request(endpoint,data=b'{\"input\":[\"A neural model learns from examples.\"]}',headers={'Content-Type':'application/json'})
with urllib.request.urlopen(req,timeout=5) as r: data=json.load(r)
vector=data['text_embedding'][0]['embedding']
assert len(vector)==384 and all(math.isfinite(n) for n in vector)
print(json.dumps({'blog_to_model_compose_dns':True,'inference':True}))
"""
        # A one-off probe uses the BLOG service's actual network/env configuration.
        # Its entrypoint is Python; no second model or backend server is started.
        result = command(*dc,'run','--rm','-T','--no-deps','--entrypoint','python','the_monkeys_blog','-c',probe,env=env)
        print(result.strip())
        print(json.dumps({'default_compose_startup':True,'registry_compose_valid':True,
                          'private_model_healthy':True,'no_infrastructure_started':True}))
    finally:
        # Find only this test project's containers, including an interrupted probe.
        ids = command('docker','ps','-aq','--filter','label=com.docker.compose.project='+project).split()
        for cid in ids:
            info=json.loads(command('docker','inspect',cid))[0]
            if info['Config']['Labels'].get('com.docker.compose.project')!=project:
                raise RuntimeError('test container ownership mismatch')
            command('docker','rm','-f','-v',cid)
        for kind in ['network','volume']:
            ids=command('docker',kind,'ls','-q','--filter','label=com.docker.compose.project='+project).split()
            for resource in ids:
                info=json.loads(command('docker',kind,'inspect',resource))[0]
                if info.get('Labels',{}).get('com.docker.compose.project')!=project:
                    raise RuntimeError('test resource ownership mismatch')
                command('docker',kind,'rm',resource)


if __name__=='__main__':
    main()
