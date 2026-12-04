import json
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path
ROOT = Path(__file__).resolve().parents[2]

class StartupContract(unittest.TestCase):

    def test_root_compose_runs_bootstrap_before_blog(self):
        result = subprocess.run(['docker', 'compose', '--env-file', str(ROOT / '.env.example'), '-f', str(ROOT / 'docker-compose.yml'), 'config', '--no-env-resolution', '--format', 'json'], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, 'Compose config rejected')
        services = json.loads(result.stdout)['services']
        for job in ('topic-definitions-init', 'topic-index-init'):
            self.assertTrue(job in services, 'Semantic startup provisioning is missing')
            self.assertEqual(services['the_monkeys_blog']['depends_on'][job]['condition'], 'service_completed_successfully')
        self.assertEqual(services['the_monkeys_blog']['depends_on']['elasticsearch-node1']['condition'], 'service_healthy')
        self.assertEqual(services['topic-definitions-init']['depends_on']['db-migrations']['condition'], 'service_completed_successfully')
        self.assertNotIn('the_monkeys_embeddings', services['topic-index-init'].get('depends_on', {}))
        self.assertEqual(services['the_monkeys_embeddings']['healthcheck']['test'][:2], ['CMD', 'python'])
    def test_registry_overlay_preserves_readiness_and_bootstrap_jobs(self):
        workflow = (ROOT / '.github/workflows/build-and-push.yml').read_text(encoding='utf-8')
        generated = workflow.split("cat > docker-compose.registry.yml << 'EOF'\n", 1)[1].split('\n          EOF', 1)[0]
        with tempfile.TemporaryDirectory(prefix='monkeys-config-test-') as work:
            overlay = Path(work) / 'registry.yml'
            overlay.write_text(textwrap.dedent(generated), encoding='utf-8')
            result = subprocess.run(['docker', 'compose', '--env-file', str(ROOT / '.env.example'), '-f', str(ROOT / 'docker-compose.yml'), '-f', str(overlay), 'config', '--no-env-resolution', '--format', 'json'], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, 'Combined Compose config rejected')
        services = json.loads(result.stdout)['services']
        for name in ('the_monkeys_blog', 'the_monkeys_activity'):
            self.assertEqual(services[name]['depends_on']['elasticsearch-node1']['condition'], 'service_healthy')
        for job in ('topic-definitions-init', 'topic-index-init'):
            self.assertEqual(services['the_monkeys_blog']['depends_on'][job]['condition'], 'service_completed_successfully')
        self.assertFalse(services['the_monkeys_embeddings']['init'])

if __name__ == '__main__':
    unittest.main()
