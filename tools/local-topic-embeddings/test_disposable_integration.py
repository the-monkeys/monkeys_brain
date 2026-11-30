"""Safety regressions for the disposable CLI harness; no Docker/ES operations."""
import json
import os
from pathlib import Path
import tempfile
import time
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import disposable_es_integration as integration

class DisposableHarnessTests(unittest.TestCase):
    def setUp(self):
        integration.ART.parent.mkdir(parents=True,exist_ok=True)
    def fixture(self, directory):
        worker=integration.Integration.__new__(integration.Integration)
        worker.started=time.monotonic()
        worker.container="owned-test-container"
        worker.run_id="owned-run"
        worker.index_uuid="owned-index-uuid"
        worker.attempted_create=False
        worker.report={"operations":[]}
        return worker
    def modules(self, root, name="operator node_modules", version="0.7.0"):
        modules=Path(root)/name
        package=modules/"@elastic"/"cli"
        (package/"dist").mkdir(parents=True)
        (package/"package.json").write_text(json.dumps({"name":"@elastic/cli","version":version}),"utf-8")
        (package/"dist"/"cli.js").write_text("// unit fixture, never executed", "utf-8")
        return modules
    def test_cli_modules_must_be_explicit_and_pinned_before_any_docker(self):
        with patch.dict(os.environ,{},clear=True), patch.object(integration.subprocess,"run") as docker:
            with self.assertRaisesRegex(ValueError,"--cli-modules|MONKEYS_ELASTIC_CLI_MODULES"):
                integration.resolve_cli_modules()
            with tempfile.TemporaryDirectory(dir=integration.ART.parent) as directory:
                with self.assertRaises(ValueError):
                    integration.resolve_cli_modules(Path(directory)/"missing")
                wrong=self.modules(directory,version="0.8.0")
                with self.assertRaisesRegex(ValueError,"0.7.0"):
                    integration.resolve_cli_modules(wrong)
                package=wrong/"@elastic"/"cli"/"package.json"
                package.write_text("not JSON", "utf-8")
                with self.assertRaises(ValueError):
                    integration.resolve_cli_modules(wrong)
            docker.assert_not_called()
    def test_cli_modules_flag_overrides_environment_and_handles_spaces(self):
        with tempfile.TemporaryDirectory(dir=integration.ART.parent) as directory:
            env_modules=self.modules(directory,"env node_modules")
            flag_modules=self.modules(directory,"flag node_modules")
            with patch.dict(os.environ,{"MONKEYS_ELASTIC_CLI_MODULES":str(env_modules)}):
                self.assertEqual(integration.resolve_cli_modules(),env_modules.resolve())
                self.assertEqual(integration.resolve_cli_modules(flag_modules),flag_modules.resolve())
    def test_generated_config_is_secret_free_scoped_and_mounted_at_ancestral_modules(self):
        with tempfile.TemporaryDirectory(dir=integration.ART.parent) as directory:
            root=Path(directory)
            artifacts=root/"artifacts"/"disposable-es"
            artifacts.mkdir(parents=True)
            (artifacts.parent/"disposable-vector-fixture.json").write_text(json.dumps({
                "Alias":integration.ALIAS,"Backing":integration.BACKING}),"utf-8")
            modules=self.modules(root)
            with patch.object(integration,"ART",artifacts), patch.dict(os.environ,{"ELASTIC_API_KEY":"must-not-copy"}):
                worker=integration.Integration(modules)
                expected={"current_context":"monkeys-local","detect_version":False,"contexts":{
                    "monkeys-local":{"allow_context_override":False,"elasticsearch":{
                        "url":"http://monkeys-organization-smoke-20261129-es-1:9200"}}}}
                self.assertEqual(json.loads(worker.config.read_text("utf-8")),expected)
                self.assertEqual(worker.config.parent,artifacts)
                commands=[]
                worker.docker=lambda args,timeout=40:(commands.append(args) or SimpleNamespace(
                    returncode=0,stdout="owned-test-container",stderr=""))
                worker.start()
                self.assertEqual(len(commands),1)
                command=commands[0]
                self.assertEqual(command[command.index("--network")+1],integration.NETWORK)
                self.assertIn(f"type=bind,source={modules.resolve()},target=/opt/node_modules,readonly",command)
                self.assertIn(f"type=bind,source={worker.config},target=/config.json,readonly",command)
                self.assertIn("--pull",command)
                self.assertNotIn("must-not-copy"," ".join(command))
    def test_payload_file_is_windows_safe_and_visible_to_bind_mount(self):
        base=integration.ART.parent
        base.mkdir(parents=True,exist_ok=True)
        with tempfile.TemporaryDirectory(dir=base) as directory, patch.object(integration,"ART",Path(directory)):
            worker=self.fixture(directory)
            def docker(args,timeout=40):
                file=args[args.index("--input-file")+1].split("/")[-1]
                self.assertFalse(any(character in file for character in ':<>\"/\\|?*'))
                self.assertIn(file,[p.name for p in Path(directory).iterdir()])
                self.assertEqual(json.loads((Path(directory)/file).read_text()),{"document":{"id":"synthetic"}})
                return SimpleNamespace(returncode=0,stdout='{"acknowledged":true}',stderr="")
            worker.docker=docker
            worker.cli("test-ai:create",payload={"document":{"id":"synthetic"}})
    def test_destructive_cleanup_confirmation_is_explicit(self):
        base=integration.ART.parent
        with tempfile.TemporaryDirectory(dir=base) as directory, patch.object(integration,"ART",Path(directory)):
            worker=self.fixture(directory)
            commands=[]
            worker.docker=lambda args,timeout=40:(commands.append(args) or SimpleNamespace(returncode=0,stdout='{"acknowledged":true}',stderr=""))
            worker.cli("cleanup:indices delete",["--index",integration.BACKING])
            worker.cli("indices delete-alias",["--index",integration.BACKING,"--name",integration.ALIAS])
            self.assertTrue(all("--yes" in command for command in commands))
    def test_identity_failure_preserves_index_but_removes_only_owned_cli_container(self):
        base=integration.ART.parent
        with tempfile.TemporaryDirectory(dir=base) as directory, patch.object(integration,"ART",Path(directory)):
            worker=self.fixture(directory)
            worker.attempted_create=True
            def mismatch(phase):
                raise RuntimeError("index UUID mismatch")
            worker.index_state=mismatch
            commands=[]
            def docker(args,timeout=40):
                commands.append(args)
                return SimpleNamespace(returncode=0,stdout="owned-run" if args[0]=="inspect" else "removed",stderr="")
            worker.docker=docker
            with self.assertRaisesRegex(RuntimeError,"UUID mismatch"):
                worker.cleanup()
            self.assertEqual([c[0] for c in commands],["inspect","rm"])
            self.assertEqual(commands[1],["rm","-f","owned-test-container"])
            self.assertFalse(worker.report["cleanup_index_removed"])
            self.assertTrue(worker.report["cli_container_removed"])
    def test_absence_requires_explicit_false(self):
        worker=self.fixture(None)
        for response in [None,{},True]:
            worker.cli=lambda *args,**kwargs:response
            with self.assertRaises(AssertionError):
                worker.absent(integration.ALIAS,"preflight")
        worker.cli=lambda *args,**kwargs:False
        worker.absent(integration.ALIAS,"preflight")

if __name__=="__main__":
    unittest.main()
