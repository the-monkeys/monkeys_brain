"""Opt-in enabled-worker test using fresh, owned Monkeys-only containers."""
import argparse
import ipaddress
import json
import os
from pathlib import Path
import secrets
import subprocess
import time
import urllib.error
import urllib.request
import uuid

ROOT = Path(__file__).resolve().parents[1]


def docker(*args):
    result = subprocess.run(['docker', *args], capture_output=True)
    if result.returncode:
        # Docker arguments may contain this disposable fixture's DB password.
        raise RuntimeError('scoped Docker operation failed')
    output = result.stdout + result.stderr if args and args[0] == 'logs' else result.stdout
    return output.decode('utf-8')


def wait_http(url, container, seconds=120):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=3) as response:
                if response.status == 200:
                    return
        except (urllib.error.URLError, OSError):
            pass
        state = json.loads(docker('inspect', container))[0]['State']
        if not state['Running']:
            raise RuntimeError('scoped integration service exited before readiness')
        time.sleep(1)
    raise RuntimeError('scoped integration service readiness timeout')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--image', required=True)
    parser.add_argument('--execute-disposable-test', action='store_true', required=True)
    parser.add_argument('--subnet', help='optional operator-verified unused private IPv4 /24 through /28')
    args = parser.parse_args()
    if args.subnet:
        subnet = ipaddress.ip_network(args.subnet)
        if subnet.version != 4 or not subnet.is_private or not 24 <= subnet.prefixlen <= 28:
            parser.error('choose an unused private IPv4 /24 through /28')
    owner = uuid.uuid4().hex
    prefix = 'monkeys-model-verify-' + owner[:10]
    label = 'com.monkeys.model-integration=' + owner
    containers = []
    network = None
    work = ROOT / 'local' / 'qa-semantic-container-20261203' / prefix
    work.mkdir(parents=True, exist_ok=False)
    fixture_path = work / 'fixture.private.json'
    password = secrets.token_urlsafe(32)
    try:
        options = ['--subnet', args.subnet] if args.subnet else []
        network = docker('network', 'create', '--label', label, *options, prefix).strip()

        def start(suffix, image, port, extra=(), memory='256m', cpus='1'):
            name = prefix + '-' + suffix
            cid = docker('run', '-d', '--name', name, '--label', label,
                '--network', network, '--cpus', cpus, '--memory', memory,
                '-p', f'127.0.0.1::{port}', *extra, image).strip()
            containers.append(cid)
            info = json.loads(docker('inspect', cid))[0]
            published = info['NetworkSettings']['Ports'][str(port)+'/tcp'][0]
            if published['HostIp'] != '127.0.0.1':
                raise RuntimeError('fixture port is not loopback-only')
            return cid, published['HostPort']

        model_id, model_port = start('model', args.image, 19259,
            ('--read-only', '--memory-swap', '256m', '--pids-limit', '64',
             '--cap-drop', 'ALL', '--security-opt', 'no-new-privileges:true',
             '--tmpfs', '/tmp:rw,noexec,nosuid,size=8m'))
        pg_id, pg_port = start('pg', 'postgres:17-alpine', 5432,
            ('-e', 'POSTGRES_DB=monkeys_semantic_container_test',
             '-e', 'POSTGRES_PASSWORD='+password))
        es_id, es_port = start('es', 'docker.elastic.co/elasticsearch/elasticsearch:8.16.1', 9200,
            ('-e', 'cluster.name='+prefix, '-e', 'discovery.type=single-node',
             '-e', 'xpack.security.enabled=false',
             '-e', 'xpack.ml.enabled=false',
             '-e', 'xpack.watcher.enabled=false',
             '-e', 'ingest.geoip.downloader.enabled=false',
             '-e', 'ES_JAVA_OPTS=-Xms512m -Xmx512m'), memory='1024m', cpus='2')
        model_url = 'http://127.0.0.1:'+model_port
        es_url = 'http://127.0.0.1:'+es_port
        wait_http(model_url+'/healthz', model_id)
        wait_http(es_url, es_id, seconds=300)
        deadline = time.monotonic()+60
        while time.monotonic() < deadline:
            result = subprocess.run(['docker','exec',pg_id,'pg_isready','-U','postgres','-d','monkeys_semantic_container_test'],capture_output=True)
            if result.returncode == 0:
                break
            time.sleep(1)
        else:
            raise RuntimeError('fixture PostgreSQL readiness timeout')
        with urllib.request.urlopen(model_url+'/_inference/text_embedding/monkeys-topic-minilm-v1', timeout=5) as response:
            model_id = json.load(response)['endpoints'][0]['service_settings']['model_id']
        fixture_path.write_text(json.dumps({'ESURL': es_url, 'ModelURL': model_url,
            'PGDSN': f'postgres://postgres:{password}@127.0.0.1:{pg_port}/monkeys_semantic_container_test?sslmode=disable',
            'ModelID': model_id}), encoding='utf-8')
        env = os.environ.copy()
        env.update({'MONKEYS_MODEL_CONTAINER_FIXTURE': str(fixture_path),
                    'GODEBUG': 'goindex=0', 'GOMAXPROCS': '2'})
        command = ['go', 'test', '-buildvcs=false', '-p', '1',
            './microservices/the_monkeys_blog/internal/topicenrichment',
            '-run', '^TestEnabledWorkerWithContainerModel$', '-count=1', '-v', '-timeout', '120s']
        result = subprocess.run(command, cwd=ROOT, env=env, capture_output=True)
        (work/'enabled-worker.log').write_bytes(result.stdout+result.stderr)
        print(result.stdout.decode('utf-8', errors='replace')[-2500:])
        if result.returncode:
            print(result.stderr.decode('utf-8', errors='replace')[-1500:])
            raise RuntimeError('enabled worker verification failed; retained scoped log')
        print(json.dumps({'passed': True, 'real_model': True, 'real_postgresql': True,
                          'real_elasticsearch': True, 'public_gateway': 'synthetic fixture',
                          'production_touched': False}))
    except Exception:
        for cid in containers:
            try:
                info = json.loads(docker('inspect', cid))[0]
                if info['Config']['Labels'].get('com.monkeys.model-integration') == owner:
                    name = info['Name'].strip('/')
                    (work/(name+'.log')).write_text(docker('logs', '--tail', '200', cid), encoding='utf-8')
                    state = info['State']
                    print(json.dumps({'fixture': name, 'running': state['Running'],
                                      'exit_code': state['ExitCode'], 'oom_killed': state['OOMKilled']}))
            except Exception:
                pass
        raise
    finally:
        for cid in reversed(containers):
            info = json.loads(docker('inspect', cid))[0]
            if info['Config']['Labels'].get('com.monkeys.model-integration') != owner:
                raise RuntimeError('container cleanup ownership mismatch')
            docker('rm', '-f', '-v', cid)
        if network:
            info = json.loads(docker('network', 'inspect', network))[0]
            if info['Labels'].get('com.monkeys.model-integration') != owner:
                raise RuntimeError('network cleanup ownership mismatch')
            docker('network', 'rm', network)
        if fixture_path.exists():
            fixture_path.unlink()


if __name__ == '__main__':
    main()
