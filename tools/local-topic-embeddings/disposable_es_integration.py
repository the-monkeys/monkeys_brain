"""Disposable ES integration. ALL Elasticsearch traffic is official Elastic CLI."""
import argparse
import copy
import hashlib
import json
import math
import os
import re
from pathlib import Path
import subprocess
import time
import uuid

ROOT=Path(__file__).resolve().parents[2]
ART=ROOT/"local/semantic-topic-model-20261130/artifacts/disposable-es"
ALIAS="monkeys-semantic-local-20261130"
BACKING=ALIAS+"-000001"
NETWORK="monkeys-organization-smoke-20261129_smoke"


def resolve_cli_modules(value=None):
    """Require an operator-selected installation; never search personal caches."""
    value=value if value is not None else os.environ.get("MONKEYS_ELASTIC_CLI_MODULES")
    if value is None or not str(value).strip():
        raise ValueError("supply --cli-modules or MONKEYS_ELASTIC_CLI_MODULES (node_modules for @elastic/cli 0.7.0)")
    modules=Path(value).expanduser().resolve()
    if any(character in str(modules) for character in (",", "\r", "\n")):
        raise ValueError("CLI modules path cannot contain Docker mount delimiters")
    package=modules/"@elastic"/"cli"
    try:
        metadata=json.loads((package/"package.json").read_text("utf-8"))
        if not isinstance(metadata,dict) or metadata.get("name")!="@elastic/cli" or metadata.get("version")!="0.7.0" or not (package/"dist"/"cli.js").is_file():
            raise ValueError("invalid pinned CLI installation")
    except (OSError,ValueError) as exc:
        raise ValueError("CLI modules must contain @elastic/cli 0.7.0 with dist/cli.js") from exc
    return modules


def write_local_cli_config():
    """Fixed verified smoke target, with no credentials or ambient settings."""
    config=ART/"cli-local-config.json"
    value={"current_context":"monkeys-local","detect_version":False,"contexts":{
        "monkeys-local":{"allow_context_override":False,"elasticsearch":{
            "url":"http://monkeys-organization-smoke-20261129-es-1:9200"}}}}
    config.write_text(json.dumps(value,indent=2),"utf-8")
    return config

def parse_json_output(text):
    try: return json.loads(text)
    except ValueError:
        for line in reversed(text.splitlines()):
            try: return json.loads(line)
            except ValueError: pass
    raise RuntimeError("official CLI did not return JSON")

class Integration:
    def __init__(self, cli_modules=None):
        self.modules=resolve_cli_modules(cli_modules)
        self.run_id=uuid.uuid4().hex
        self.name="monkeys-semantic-vector-test-"+self.run_id[:10]
        self.container=None
        self.index_uuid=None
        self.attempted_create=False
        self.started=time.monotonic()
        self.report={"run_id":self.run_id,"alias":ALIAS,"backing":BACKING,"operations":[],"assertions":[],
                     "transport":"official @elastic/cli 0.7.0 in node:22-alpine; no ES SDK/raw HTTP",
                     "fixture_adapter":"exact topicvectors capture + real native-core English vectors"}
        ART.mkdir(parents=True,exist_ok=True)
        self.fixture=json.loads((ART.parent/"disposable-vector-fixture.json").read_text("utf-8"))
        assert self.fixture["Alias"]==ALIAS and self.fixture["Backing"]==BACKING
        self.config=write_local_cli_config()
    def save(self):
        (ART/"report.json").write_text(json.dumps(self.report,indent=2),"utf-8")
    def docker(self,args,timeout=40):
        return subprocess.run(["docker",*args],capture_output=True,text=True,encoding="utf-8",errors="replace",
                              timeout=timeout,stdin=subprocess.DEVNULL)
    def start(self):
        cmd=["run","--pull","never","-d","--rm","--name",self.name,"--label","monkeys.semantic.test_run="+self.run_id,
             "--network",NETWORK,"--cpus","0.5","--memory","384m",
             "--mount",f"type=bind,source={self.modules},target=/opt/node_modules,readonly",
             "--mount",f"type=bind,source={self.config},target=/config.json,readonly",
             "--mount",f"type=bind,source={ART},target=/fixtures,readonly",
             "node:22-alpine","node","-e","setInterval(()=>{},1000)"]
        r=self.docker(cmd);assert r.returncode==0,r.stderr
        self.container=r.stdout.strip()
        self.report["cli_container_id"]=self.container
        self.save()
    def cli(self,operation,arguments=(),payload=None,expect_error=False,help_only=False):
        if time.monotonic()-self.started>600 and not operation.startswith("cleanup"):
            raise RuntimeError("bounded integration time exceeded")
        number=len(self.report["operations"])
        extra=list(arguments)
        if payload is not None:
            safe_operation=re.sub(r"[^A-Za-z0-9._-]+", "-", operation)
            filename=f"{number:02d}-{safe_operation}.input.json"
            (ART/filename).write_text(json.dumps(payload,separators=(",",":")),"utf-8")
            extra+=["--input-file","/fixtures/"+filename]
        path=operation.split(":")[-1].split()
        if path in (["indices","delete"], ["indices","delete-alias"]):
            extra.append("--yes")
        cmd=["exec",self.container,"node","/opt/node_modules/@elastic/cli/dist/cli.js","--config-file","/config.json",
             "stack","es",*path,*extra,"--json"]
        if help_only: cmd+=["--help"]
        r=self.docker(cmd,timeout=45)
        (ART/f"{number:02d}.stdout.json").write_text(r.stdout,"utf-8")
        (ART/f"{number:02d}.stderr.txt").write_text(r.stderr,"utf-8")
        value=parse_json_output(r.stdout if r.stdout.strip() else r.stderr)
        entry={"step":operation,"arguments":extra,"exit_code":r.returncode,"response_file":f"{number:02d}.stdout.json"}
        self.report["operations"].append(entry);self.save()
        print(json.dumps({"step":operation,"exit":r.returncode}),flush=True)
        if expect_error:
            assert r.returncode!=0 and isinstance(value,dict) and "error" in value,(operation,value)
        else:
            assert r.returncode==0,(operation,value)
        return value
    def absent(self,name,phase):
        value=self.cli(phase+":indices exists",["--index",name])
        assert value is False,(name,value)
    def index_state(self,phase):
        value=self.cli(phase+":indices get",["--index",BACKING])
        assert set(value)=={BACKING},value
        state=value[BACKING]
        assert state["mappings"]["_meta"]["local_test_run_id"]==self.run_id,"ownership marker mismatch"
        actual=state["settings"]["index"]["uuid"]
        if self.index_uuid is not None: assert actual==self.index_uuid,"index UUID changed"
        else: self.index_uuid=actual
        assert set(state.get("aliases",{})) <= {ALIAS},"unexpected alias; refuse mutation"
        return value
    def document(self,name,body,id,operation,props,expect_error=False):
        assert operation in ("create","index")
        payload={"index":ALIAS,"id":id,"document":body,"require_alias":True,"refresh":"wait_for"}
        if operation=="index":payload["op_type"]="create"
        assert set(payload)<=set(props),(operation,"unsupported CLI fields",set(payload)-set(props))
        return self.cli(name+":"+operation,payload=payload,expect_error=expect_error)
    def run(self):
        info=self.cli("info");assert info["version"]["number"]=="8.16.1"
        self.report["es_version"]=info["version"]["number"]
        self.absent(ALIAS,"before-alias")
        self.absent(BACKING,"before-backing")
        create_schema=self.cli("schema:create",help_only=True)
        create_props=create_schema["properties"]
        operation="create"
        if "require_alias" not in create_props:
            index_schema=self.cli("schema:index",help_only=True)
            create_props=index_schema["properties"];operation="index"
        assert "require_alias" in create_props,"official CLI lacks alias guard"
        self.report["document_operation"]=operation
        self.report["create_query_translation"]="op_type=create" if operation=="index" else "_create"
        mapping=copy.deepcopy(self.fixture["Mapping"]["Body"])
        assert mapping["aliases"]=={ALIAS:{"is_write_index":True}}
        assert mapping["settings"]=={"number_of_shards":1,"number_of_replicas":0}
        mapping["mappings"]["_meta"]["local_test_run_id"]=self.run_id
        self.attempted_create=True
        result=self.cli("indices create",payload={"index":BACKING,**mapping})
        assert result["acknowledged"] and result["index"]==BACKING
        state=self.index_state("created")
        self.report["index_uuid"]=self.index_uuid
        mapped=state[BACKING]
        assert mapped["aliases"][ALIAS]["is_write_index"] is True
        props=mapped["mappings"]["properties"]
        assert props["vector"]["dims"]==384 and props["vector"]["index_options"]["type"]=="hnsw"
        assert mapped["mappings"]["dynamic"]=="strict"
        assert mapped["mappings"]["_meta"]["model_id"]==self.fixture["Model"]
        (ART/"actual-mapping.json").write_text(json.dumps({BACKING:{"mappings":mapped["mappings"]}}),"utf-8")
        self.report["assertions"].append("actual parent mapping accepted: strict 384D cosine HNSW, single write alias and model pin")
        for doc in self.fixture["Documents"]:
            assert doc["Request"]["URL"].startswith("/"+ALIAS+"/_create/")
            assert "require_alias=true&refresh=wait_for" in doc["Request"]["URL"]
            result=self.document(doc["Name"],doc["Request"]["Body"],doc["ID"],operation,create_props)
            assert result["result"]=="created"
        first=self.fixture["Documents"][0]
        conflict=self.document("idempotent-replay",first["Request"]["Body"],first["ID"],operation,create_props,True)
        assert conflict["error"]["status_code"]==409,conflict
        existing=self.cli("get",["--index",ALIAS,"--id",first["ID"]])
        assert existing["found"] is True and existing["_source"]==first["Request"]["Body"]
        self.report["assertions"].append("create replay returns 409; GET confirms identical immutable document and vector")
        base_ids={doc["ID"] for doc in self.fixture["Documents"][:4]}
        all_ids={doc["ID"] for doc in self.fixture["Documents"]}
        evil=all_ids-base_ids
        for query in self.fixture["Queries"]:
            response=self.cli(query["Name"]+":search",payload={"index":ALIAS,**query["Request"]["Body"]})
            assert response["timed_out"] is False and response["_shards"]["failed"]==0
            hits=response["hits"]["hits"]
            assert hits and hits[0]["_id"]==query["ExpectedFirst"],(query["Name"],[(h["_id"],h["_score"]) for h in hits])
            assert all(hit["_id"] in base_ids and hit["_id"] in query["Allowed"] for hit in hits)
            for hit in hits:
                assert hit["_source"]["topic_id"]==41 and hit["_source"]["model_id"]==self.fixture["Model"]
                document=next(d for d in self.fixture["Documents"] if d["ID"]==hit["_id"])
                vector=document["Request"]["Body"]["vector"]
                dot=sum(x*y for x,y in zip(vector,query["Vector"]))
                assert abs((2*hit["_score"]-1)-dot)<1e-4,(hit["_score"],dot)
            (ART/(query["Name"]+".response.json")).write_text(json.dumps(response),"utf-8")
        unfiltered=copy.deepcopy(self.fixture["Queries"][0]["Request"]["Body"])
        unfiltered["knn"].pop("filter")
        unfiltered["size"]=2;unfiltered["knn"]["k"]=2
        response=self.cli("adversary-positive-control:search",payload={"index":ALIAS,**unfiltered})
        assert {h["_id"] for h in response["hits"]["hits"]}==evil,"adversarial vectors did not win without filters"
        self.report["assertions"].append("real model AI/fashion nearest hits correct; cosine scores match; wrong-model and foreign-topic adversaries excluded; allowed-ID filter enforced")
        count=self.cli("count",["--index",ALIAS]);assert count["count"]==6
        self.index_state("before-alias-remove")
        result=self.cli("indices delete-alias",["--index",BACKING,"--name",ALIAS])
        assert result["acknowledged"] is True
        self.absent(ALIAS,"alias-removed")
        rejection=self.document("missing-alias-no-autocreate",first["Request"]["Body"],first["ID"],operation,create_props,True)
        assert rejection["error"]["status_code"] in (400,404),rejection
        self.absent(ALIAS,"after-rejected-write")
        state=self.index_state("backing-preserved")
        assert state[BACKING].get("aliases",{})=={}
        count=self.cli("count",["--index",BACKING]);assert count["count"]==6
        self.report["assertions"].append("removing only owned alias makes require_alias=true create fail; no bare alias index auto-created; backing retains exactly six test documents")
        self.report["passed"]=True;self.save()
    def cleanup(self):
        cleanup_error=None
        try:
            if self.attempted_create:
                try:
                    state=self.index_state("cleanup-identity")
                    self.report["cleanup_identity"]={"uuid":self.index_uuid,"run_id":self.run_id,"aliases":list(state[BACKING].get("aliases",{}))}
                    result=self.cli("cleanup:indices delete",["--index",BACKING])
                    assert result["acknowledged"] is True
                    self.absent(BACKING,"cleanup-backing-absent")
                    self.absent(ALIAS,"cleanup-alias-absent")
                    self.report["cleanup_index_removed"]=True
                except Exception as exc:
                    self.report["cleanup_index_removed"]=False
                    self.report["cleanup_error"]=str(exc)
                    cleanup_error=exc
        finally:
            if self.container:
                r=self.docker(["inspect",self.container,"--format",'{{index .Config.Labels "monkeys.semantic.test_run"}}'])
                assert r.returncode==0 and r.stdout.strip()==self.run_id,"CLI container identity mismatch"
                r=self.docker(["rm","-f",self.container]);assert r.returncode==0,r.stderr
                self.report["cli_container_removed"]=True
            self.save()
        if cleanup_error is not None:
            raise cleanup_error

if __name__=="__main__":
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--execute-disposable-index-test",action="store_true")
    parser.add_argument("--cli-modules",help="operator-supplied node_modules containing @elastic/cli 0.7.0; defaults to MONKEYS_ELASTIC_CLI_MODULES")
    args=parser.parse_args()
    if not args.execute_disposable_index_test:
        parser.error("explicit disposable integration execution required")
    try:
        test=Integration(args.cli_modules)
    except ValueError as exc:
        parser.error(str(exc))
    try:
        test.start()
        test.run()
    except Exception as exc:
        test.report["failure"]=str(exc)
        test.save()
        raise
    finally:
        test.cleanup()
    print(json.dumps({"passed":test.report.get("passed"),"cleanup_index_removed":test.report.get("cleanup_index_removed"),
                      "assertions":test.report["assertions"],"report":str(ART/"report.json")}),flush=True)
