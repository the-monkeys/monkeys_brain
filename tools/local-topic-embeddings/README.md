# English local topic embedding TEST option

This is a local HTTP test facade, **not Elasticsearch**, a production inference
endpoint, a vector database, or production activation. Default helper preparation
and serving change no application configuration, .env, article, topic, follower,
container, or Elasticsearch data. The separately opted-in disposable Elasticsearch
test below creates and removes only its named synthetic test index and CLI container.

## Exact active model

- Publisher: sentence-transformers/all-MiniLM-L6-v2.
- Immutable revision: 1110a243fdf4706b3f48f1d95db1a4f5529b4d41.
- Official ONNX file: onnx/model_quint8_avx2.onnx (23,046,789 bytes).
- Weight SHA256: b941bf19f1f1283680f449fa6a7336bb5600bdcd5f84d10ddc5cd72218a0fd21.
- Publisher-declared license: Apache-2.0, not the superseded E5 model's MIT license.
- 384 dimensions; about 22.7 million parameters; English model.
- Total selected English assets: 23,525,092 bytes (~22.44 MiB).
- model.lock.json pins the revision, every asset size/SHA256, and original Git blob.
- The downloader takes only explicitly listed official files. Existing assets are
  SHA256 checked, partial files are retained, and cumulative transfer is bounded.
- The server re-verifies all asset hashes at every startup and never downloads.

Primary sources (read the checked/cache-pinned README and pooling configuration):
- https://huggingface.co/sentence-transformers/all-MiniLM-L6-v2
- https://huggingface.co/sentence-transformers/all-MiniLM-L6-v2/tree/1110a243fdf4706b3f48f1d95db1a4f5529b4d41/onnx
- https://huggingface.co/sentence-transformers/all-MiniLM-L6-v2/blob/1110a243fdf4706b3f48f1d95db1a4f5529b4d41/1_Pooling/config.json
- https://huggingface.co/sentence-transformers/all-MiniLM-L6-v2/blob/1110a243fdf4706b3f48f1d95db1a4f5529b4d41/sentence_bert_config.json

The pinned publisher pooling configuration requires attention-mask-aware mean
pooling, not CLS/max pooling; L2 normalization follows mean pooling. There is **no
E5 query/passage prefix** and no extra text normalization beyond the official
tokenizer. Native tokenizer truncation/padding are disabled.

The model card's sentence encoder default is **256 word pieces**. We reject above
256 tokens, including special tokens, with HTTP 413 rather than truncate. This is
stricter than the earlier E5 option's 512-token ceiling and is explicit in the
provider model ID. The core caller should treat 413/422 as invalid input, not an
inference outage, and must not silently trim article bodies.

Provider model ID:
sentence-transformers/all-MiniLM-L6-v2@1110a243fdf4706b3f48f1d95db1a4f5529b4d41+onnx-quint8-avx2-mean-l2-max256-plain-v1

## Reproduce from the backend checkout (PowerShell)

The pinned filelock release requires Python 3.11 or newer. The service image
uses Python 3.12. If the default interpreter is older, pass
`-Python "C:/Python312/python.exe"` to setup when creating the isolated environment.
If the existing venv uses Python 3.10, preserve it outside the setup path before
creating a new one. Keep the sibling model and artifacts directories intact.
Run setup online once to update the pinned packages before using offline mode.

    & ./tools/local-topic-embeddings/setup.ps1
    & ./tools/local-topic-embeddings/start.ps1

setup.ps1 creates/reuses only local/semantic-topic-model-20261130/venv. Pinned CPU
dependencies are installed there, never through global pip. requirements.lock.txt
pins all installed transitive versions. No Torch, GPU runtime, paid API, or model
hub runtime download is used. Pip's cache is inside the assigned ignored folder.

Once prepared, verification and serving need no external network:

    & ./tools/local-topic-embeddings/setup.ps1 -Offline
    & ./tools/local-topic-embeddings/start.ps1

The launcher verifies that there is no listener on the preferred port and then
verifies its own PID owns the actual IPv4 loopback listener. An occupied listener
is never stopped. It launches a hidden window and writes only scoped artifacts.

Venv Python: local/semantic-topic-model-20261130/venv/Scripts/python.exe
Active assets: local/semantic-topic-model-20261130/model-en-minilm/
State/logs/results: local/semantic-topic-model-20261130/artifacts/

## HTTP contract

Bind: 127.0.0.1 only; preferred port 19259; single request at a time.
GET and POST: /_inference/text_embedding/monkeys-local-e5

The existing endpoint identifier is retained **only for caller compatibility**;
it does not identify the active model as E5. GET explicitly reports service
monkeys-local-onnx, the exact English provider model ID, dimensions=384,
max_input_tokens=256, and the fixed preprocessing version. It never claims to be
an Elasticsearch service.

POST example: {"input":["A neural model learns from examples."],"input_type":"ingest"}
POST response: {"model_id":"<exact pinned ID>","text_embedding":[{"embedding":[...]}]}
input_type may be omitted, ingest, search or classification; all use the same plain
MiniLM encoding. Unknown keys, duplicate JSON keys, invalid UTF-8/surrogates,
non-finite JSON, trailing JSON, empty/non-string inputs and invalid counts fail.
At most 16 inputs, 8,192 decoded UTF-8 bytes per input, and a 256 KiB request body.
Token overflow, byte overflow, and oversized bodies return 413. Invalid input
shape/count returns 422. Wrong content type returns 415. Inputs are all token
checked before any inference; valid batches are computed sequentially.

Native common/topicsemantics.ESInference can consume this GET/POST format. Parent
owns separate EmbeddingBaseURL integration. This helper never edits provider or
application settings, credentials, .env or production configuration.

## Resources and privacy

ORT CPUExecutionProvider only, one intra-op thread, one inter-op thread, sequential
execution; numerical-library parallelism disabled. The helper alone is affined to
one allowed logical CPU. OS/native housekeeping threads and a memory-watchdog
thread still exist; OS thread count is not a claim of additional compute slots.
The actual observed OS thread count is in resource-probe.json.

After measured startup and worst-valid-shape testing, the budget was reduced from
1.5 GiB to **256 MiB**. This is a cap, not observed usage. A Windows Job object
enforces private-commit allocation limits; an independent watchdog samples its
own RSS/private/peak working set every 100 ms and exits the helper above the cap.
Failure to read memory also stops the helper. Telemetry-file locking cannot
disable enforcement. On platforms without Windows jobs the watchdog remains.

No input/request/exception text is logged. Server diagnostics are static;
artifacts contain identity, numeric measurements and public synthetic fixture IDs.
The runtime loads local files only; HF_HUB_OFFLINE/TRANSFORMERS_OFFLINE are set.
After installation the helper itself makes no outbound connections.

## Run tests and measurements

    $python = "./local/semantic-topic-model-20261130/venv/Scripts/python.exe"
    $env:PYTHONDONTWRITEBYTECODE = "1"
    & $python -m unittest discover -s ./tools/local-topic-embeddings -v
    & $python ./tools/local-topic-embeddings/benchmark.py
    & $python ./tools/local-topic-embeddings/probe.py
    $env:GOMAXPROCS = "2"
    $env:MONKEYS_LOCAL_EMBEDDINGS_TEST_URL = "http://127.0.0.1:19259"
    go test -p 2 ./tools/local-topic-embeddings -count=1

The Go test is skipped without explicit loopback opt-in; it uses the actual native
core provider against this model, performing only GET/POST inference.

benchmark-v1.json is a frozen English fixture: four prototype definitions and 32
clear held-out-relative-to-prototype examples across AI models, fashion models,
mathematics and programming, plus four ambiguous and four mixed-topic audits.
There is no fine tuning, threshold optimization, standard benchmark or claim that
fixtures were absent from pretraining. Fixed illustrative thresholds are 0.35
similarity and 0.08 top-two margin. Read coverage and accepted precision together.
The initial English run ranked 32/32 clear cases correctly, but accepted only
17/32 and accepted 3/4 mixed-topic audits. Those mixed-topic admissions are a real
limitation; this is not evidence that production quality or thresholds are ready.
No 100,000-item scale, traffic, registration, or revenue claim is made.

benchmark-english-v1.json and resource-probe.json under artifacts contain actual
runs, latency, norms/bounds checks, dataset hash, CPU affinity and measured RAM.
probe.py tests 16 maximum-length 256-token inputs and real 257-token rejection.

## Stop only this helper

Read artifacts/server-state.json, confirm that PID's command line points to this
server.py, then Stop-Process -Id <verified PID>. Never stop processes by Python
name or touch other Docker projects. A stopped helper can be restarted with
start.ps1; completed/partial model downloads are retained.

The superseded multilingual model/process was stopped. Its previously downloaded
files and artifacts remain **unused**, labelled MULTILINGUAL-UNUSED.txt in the
ignored local folder. They were not recursively cleaned up and are not loaded,
downloaded, or benchmarked by the current English setup.


## Optional disposable Elasticsearch integration

This test requires the already prepared English helper on 127.0.0.1:19259,
Go dependencies, Docker with the existing node:22-alpine image, and the verified
local smoke Elasticsearch 8.16.1 network. It does not install a CLI, discover npm
caches, start Elasticsearch, or change application configuration. The operator
must explicitly supply a node_modules directory containing the official
@elastic/cli **0.7.0** package and dist/cli.js. An incorrect or missing installation
fails before Docker starts. Supply --cli-modules or MONKEYS_ELASTIC_CLI_MODULES;
the flag takes precedence. Paths with spaces are supported.

From the backend checkout (PowerShell):

    $python = "./local/semantic-topic-model-20261130/venv/Scripts/python.exe"
    $env:GOMAXPROCS = "2"
    $env:MONKEYS_LOCAL_EMBEDDINGS_TEST_URL = "http://127.0.0.1:19259"
    $env:MONKEYS_EXPORT_LOCAL_VECTOR_FIXTURE = "1"
    go test -p 2 ./tools/local-topic-embeddings -run '^TestExportDisposableVectorFixtures$' -count=1
    Remove-Item Env:MONKEYS_EXPORT_LOCAL_VECTOR_FIXTURE
    & $python ./tools/local-topic-embeddings/disposable_es_integration.py --cli-modules '<operator-supplied-node_modules>' --execute-disposable-index-test

The harness generates cli-local-config.json under the ignored
local/semantic-topic-model-20261130/artifacts/disposable-es/ directory. Its only
context targets http://monkeys-organization-smoke-20261129-es-1:9200 on Docker
network monkeys-organization-smoke-20261129_smoke; context override and version
detection are disabled. It copies no keys, credentials, existing user CLI config,
or environment settings. There is no arbitrary endpoint override.

The operator-selected modules are mounted read-only at /opt/node_modules so Node
can resolve ancestral dependencies. The generated config is mounted read-only at
/config.json. Every Elasticsearch operation uses the official CLI. The temporary
CLI container is limited to 0.5 CPU and 384 MiB; each CLI command has a 45-second
limit and the main test a 600-second limit, with cleanup allowed afterward.

Both monkeys-semantic-local-20261130 and its backing index
monkeys-semantic-local-20261130-000001 must be absent before creation. Six synthetic
documents test actual parent HNSW requests, model/topic/allowed-ID filters,
immutable-create replay, and require_alias protection after alias removal.
Cleanup checks the per-run ownership marker and backing UUID before deleting only
this test index; container removal checks its per-run label. Existing names or
identity mismatches fail closed. JSON evidence and responses remain in the ignored
artifacts directory. Inspect report.json for both successful test and cleanup.

Native adapter validation of recorded real CLI responses can then be run without
further Elasticsearch operations:

    $env:MONKEYS_REPLAY_LOCAL_VECTOR_RESULTS = "1"
    go test -p 2 ./tools/local-topic-embeddings -run '^TestNativeAdapterParsesActualDisposableCLIResults$' -count=1

Offline Python safety tests use fake Docker callbacks and do not contact
Elasticsearch:

    & $python -m unittest discover -s ./tools/local-topic-embeddings -v

The historical failed transport diagnostic is not part of this helper's feature
files; retained diagnostics belong only under ignored local artifacts.
