# Topic semantics operations

This is an operator-only registry tool. It manages explicit sense definitions, not
legacy topics, author labels, follows, article content, or publication status.
It never provisions a model, invokes inference, opens Elasticsearch connections,
creates an index, or changes public API metadata.

## Commands

Run from the repository root or a descendant. The shared config loader discovers
the root and loads its environment configuration. No credential flags are accepted.

    go run ./microservices/the_monkeys_blog/cmd/topic-senses --manifest review.json
    go run ./microservices/the_monkeys_blog/cmd/topic-senses --manifest single-definition.json --apply
    go run ./microservices/the_monkeys_blog/cmd/topic-senses --mapping

The default manifest source is standard input (also selectable with --manifest -).
Paths are relative to the invocation directory. --help does not load configuration.

### Default: offline dry run

Dry run reads and validates the entire manifest and emits a normalized JSON plan.
It loads no configuration and makes no DB or HTTP call. Its database_checked=false
field is intentional: a valid offline plan does not prove that a topic exists,
that a version is current, or that tables/migrations are deployed.

Multiple definitions are supported in this plan only. There is no bulk apply.

### Apply: exactly one definition

--apply is required for any registry write. More than one definition is rejected
before configuration or DB access, so a multi-item invocation cannot partially
commit. A one-definition invocation:

1. Validates the complete manifest and all local bounds.
2. Opens the configured primary PostgreSQL pool only for this explicit operation.
3. In a read-only repeatable-read transaction, checks the existing topics.id and
   the current topic_senses definition_version and payload for (topic_id, sense_slug).
4. Requires expected_version=0 for a missing sense, or the exact current version
   for an existing sense. An exact immediate-successor payload retry is also
   admitted: a lost create receipt can retry expected_version=0 at current version
   1; a lost update receipt can retry n at current n+1. Every payload field must
   match for this retry exception. Older versions (including ABA-equal payloads),
   unequal immediate-successor retries and future versions still conflict.
   Exact-current-version requests may apply reviewed changed payloads normally.
5. Calls topicregistry.Store.Upsert once. The registry owns its write transaction
   and repeats optimistic-concurrency validation. A conflicting concurrent edit after
   preflight is rejected; there is no bypass or automatic retry.

The receipt includes only the committed sense ID, immutable topic/slug identity
and definition version. Registry identity and version behavior are not overridden.
Changing topic_id or sense_slug identifies a different sense, not a rename.
An exact existing definition can remain a registry no-op rather than incrementing.

Read current IDs/versions through authorized registry management before preparing
the manifest. Repeated --apply invocations are separate transactions: a sequence
of operator commands is not an atomic batch. If acknowledgement output fails
after commit, the exit status is nonzero and diagnostics say committed; inspect
the registry before retrying. Do not infer rollback from an output failure.

## Manifest

The exact shape is:

    {
      "definitions": [
        {
          "definition": {
            "topic_id": 17,
            "sense_slug": "ai-language-model",
            "display_label": "AI language models",
            "category": "Technology",
            "definition": "Technical architecture, hosting and evaluation of language models.",
            "taxonomy_version": "reviewed-v1",
            "active": true
          },
          "expected_version": 0
        }
      ]
    }

This is an illustration, not an approved assignment or a topic ID to use blindly.

All fields are required, including active and expected_version. Inactive
definitions are explicit retirements; omission/null never means retirement.
Unknown keys, duplicate JSON keys (at every depth), duplicate immutable identities,
trailing JSON, null required fields, invalid UTF-8 and invalid numeric types fail.

Bounds:
- At most 2 MiB UTF-8 JSON and 1..1,000 definitions per offline plan.
- topic_id: positive PostgreSQL INTEGER range.
- expected_version: nonnegative int64 below its maximum; 0 means create or an
  exact lost-create-receipt retry at current version 1.
- sense_slug: 1..80 lowercase ASCII letters/digits separated by hyphens.
- taxonomy_version: 1..64 ASCII letters/digits/dot/underscore/hyphen, starting
  with a letter or digit.
- display_label: 1..160 Unicode characters; category: 1..100.
- definition: 1..4,000 Unicode characters AND at most 4,096 UTF-8 bytes.
- Display fields need meaningful letters/numbers. Only definitions allow newline
  and tab; other control characters are forbidden.

Human-text edges are trimmed to match the registry's management normalization,
and the plan shows those values. Nothing truncates text or rewrites author input.
The authoritative registry validator and transaction still run during apply.

## Configuration and TLS

Apply uses config.Postgresql.PrimaryDB and TopicSemantics.DBSSLMode through the
shared topicenrichment.PostgresDSN helper. Blank DBSSLMode means require.
The environment binding is TOPIC_SEMANTICS_DB_SSLMODE.

Supported modes: require, verify-ca, verify-full, disable. The CLI additionally
restricts explicit disable to localhost or a loopback IP. Use it only for an
isolated local fixture. There is no allow/prefer fallback. The shared DSN helper
URL-escapes credentials and sets connect_timeout=5. Apply has a 15-second caller
deadline; the registry also owns a shorter write-operation deadline.

Registry management does not require the background classifier to be enabled.
The CLI never prints .env contents, dumps configuration, echoes DSNs, or
prints upstream database errors. The shared config loader consumes root environment
settings in the operator's process; keep credentials out of manifests and commands.

## Mapping-only mode

--mapping requires configured TopicSemantics.Index (the dedicated write alias), ModelID and Dimensions.
It calls common/topicvectors.Mapping using a non-network Doer and prints the
mapping JSON only, including the configured write alias. Apply that body to a new backing index such as the alias name plus -000001, never to an index named exactly like its alias. The background feature may remain disabled.

--shards defaults to 1 (range 1..8); --replicas defaults to 1 (range 0..3).
These flags are mapping-only. --mapping cannot combine with --apply or a manifest
file. Known article alias/index-family names are refused as mapping targets.
Mapping version is owned by common/topicvectors; there is no version override.

Printing a mapping does not establish cluster version, model availability, license,
capacity, correct deployed mappings, or semantic model quality. Use the installed
Elastic CLI for separately authorized inspection/provisioning of the dedicated
index. There is no raw HTTP fallback in this tool and no automatic index creation.

## Disabled-by-default background runtime

The CLI and the background runner are separate. Empty/default TopicSemantics
configuration leaves the runner disabled. Registry review/apply and mapping
printing do not enable it. The application reads settings at startup; this CLI
does not reload or start a running worker.

When enabling the runner, configure these fields through private deployment
configuration, not a committed .env or command-line credential argument:

- TOPIC_SEMANTICS_ENABLED: explicit opt-in; keep false while provisioning.
- TOPIC_SEMANTICS_PUBLIC_API_URL: the matching deployment's ordinary anonymous
  API base, ending in /api/v2. Not the site homepage or an embedding origin.
  The worker reads /blog/<id> without viewer cookies, Authorization or crawler
  proof and does not follow redirects. It verifies current anonymous eligibility
  and that the returned author content matches its source snapshot before
  inference and again before the conditional projection write. Denial, stale
  content or unavailable policy is not permission to classify a private body.
- TOPIC_SEMANTICS_EMBEDDING_BASE_URL: optional. Empty uses the native ES origin
  and its existing authenticated transport. Nonempty uses a separate
  http.DefaultTransport, with no ES Authorization/credentials forwarded. Use
  the approved loopback facade for local tests; the URL validator itself accepts
  HTTP(S) origins and is not a loopback/network allowlist.
- TOPIC_SEMANTICS_SIGNING_KEY: a dedicated private, high-entropy secret of at
  least 32 bytes. Keep it out of model settings, manifests, URLs, public DTOs,
  logs and source control. The writer and public metadata verifier must use
  consistent signing configuration. Rotation affects existing projection
  verification; verify reclassification behavior before rotating rather than
  assuming an automatic re-sign/backfill.
- TOPIC_SEMANTICS_DB_SSLMODE: blank means require. The CLI's additional
  loopback-only disable restriction remains as described above.
- TOPIC_SEMANTICS_INDEX, MODEL_ID, INFERENCE_ENDPOINT, DIMENSIONS: explicit
  dedicated definition-index and pinned inference identity. Metadata and every
  returned vector must match the pin. Index dimensions/model metadata must agree.
- TOPIC_SEMANTICS_MIN_SIMILARITY and MIN_MARGIN: deliberately chosen similarity
  and abstention thresholds, each greater than 0 and at most 1. Cosine similarity
  is not a probability. Fixture thresholds are not deployment recommendations.
- TOPIC_SEMANTICS_INTERVAL_SECONDS: 30..86,400; BATCH_SIZE: 1..100 source records.
  These are traversal settings, not inference concurrency or throughput promises.

Source code: config/topic_semantics.go and
microservices/the_monkeys_blog/internal/topicenrichment/runtime.go,
public_policy.go, processor.go and runner.go. Do not mix a local source index with
an unrelated production/public API and call the result a verified deployment.

### Local English ONNX TEST facade

The local helper is standalone HTTP test infrastructure, **not an ES cluster or
production endpoint**. Native vector storage/search still uses the separately
configured ES transport; the facade only supplies embeddings.

The inspected local report is
local/semantic-topic-model-20261130/artifacts/ready-report.json, with fixture
details in benchmark-english-v1.json. Asset pins are in
tools/local-topic-embeddings/model.lock.json and the local
model-en-minilm/verified-assets.json. These reports are local evidence, not
production readiness or a globally representative quality evaluation.

Current reported model:
- sentence-transformers/all-MiniLM-L6-v2, English.
- Revision: 1110a243fdf4706b3f48f1d95db1a4f5529b4d41.
- ONNX file: onnx/model_quint8_avx2.onnx; reported license Apache-2.0.
- Weight SHA-256:
  b941bf19f1f1283680f449fa6a7336bb5600bdcd5f84d10ddc5cd72218a0fd21.
- 384 dimensions; attention-mask mean pooling followed by L2 normalization.
- Preprocessing pin: onnx-quint8-avx2-mean-l2-max256-plain-v1.
- Full configured model ID:
  sentence-transformers/all-MiniLM-L6-v2@1110a243fdf4706b3f48f1d95db1a4f5529b4d41+onnx-quint8-avx2-mean-l2-max256-plain-v1.

Preferred origin is http://127.0.0.1:19259. The retained endpoint ID
monkeys-local-e5 is a compatibility name, **not evidence that E5 is active**.
The earlier multilingual assets are unused. Do not claim multilingual quality
from their presence or route non-English content on that assumption.

For an already prepared local fixture, use the helper owner's documented offline
setup and launcher:

    & ./tools/local-topic-embeddings/setup.ps1 -Offline
    & ./tools/local-topic-embeddings/start.ps1

These are separate operator actions, not actions performed by this CLI or this
guide update. Consult tools/local-topic-embeddings/README.md before using them.
Initial downloads/installation require their own authorization; no preparation
or model download occurs during registry management. The launcher checks its
own loopback listener and does not stop an occupied port.

The helper verifies pinned assets and serves Elastic-compatible GET/POST only.
It accepts at most 16 inputs, 8,192 UTF-8 bytes per input, and **256 tokens per
input including special tokens**. It does not silently truncate or chunk input.
Model window limits are independent of the core's byte limits. POST overflow
returns 413, and unsupported shapes/counts return 422. The adapter maps those
POST statuses to ErrInvalidInput; the runner skips that source on the current
pass. GET 413/422 remains ErrUnavailable. Error bodies are not returned to the
caller, and the adapter does not retry the request.

The report records CPU-only execution, one intra-op and one inter-op thread,
a one-logical-CPU affinity and a 256 MiB local process cap. These settings and
measurements do not establish production capacity.

The report's small English fixture set had 32/32 clear top-ranked matches, but
only 17/32 were accepted at similarity .35 / margin .08. Four ambiguous fixtures
abstained; only one of four mixed-meaning fixtures abstained. Mixed-input behavior
is therefore still a quality limitation. This is not a production precision,
coverage, language-support or safe-auto-classification claim.

## Manual provisioning and activation order

No CLI or runtime startup step seeds registry definitions, creates an index,
provisions a model, installs a license, or changes legacy topics.

1. Keep TOPIC_SEMANTICS_ENABLED false. Review the target deployment, data,
   credentials, current source privacy policy and rollback configuration.
2. Use the project's separately approved migration procedure for
   schema/000027_topic_senses.up.sql. The operator CLI does not run migrations.
   Verify the existing legacy topic IDs; never seed replacement topics or move
   their categories/follows to satisfy a definition manifest.
3. Separately prepare and verify the pinned provider/model. Native ES inference
   needs the deployed version, model, inference endpoint, license and resources
   checked through the installed Elastic CLI. The local ONNX facade is an
   optional test alternative, not proof that these production prerequisites exist.
4. Choose a new dedicated topic-definition write alias and one backing index. Print --mapping with the
   configured model/dimensions. Review and provision that exact index through
   separately authorized Elastic CLI operations, then inspect the deployed
   mapping and write alias. Runtime creates definition documents only with require_alias=true and refresh=wait_for; a missing alias cannot silently recreate a dynamically mapped index. Never apply it over the article alias/index. No raw HTTP fallback
   or index provisioning is hidden in this tool.
5. Review explicit sense definitions against the original topic IDs and wording.
   Run the offline plan; apply one reviewed definition at a time with its expected
   version. Preserve opaque sense IDs and (topic_id, sense_slug) identity. Native
   publishing and asynchronous unseen-topic creation under General stay unchanged.
6. Verify the matching anonymous /api/v2 source policy, private signing key,
   provider pin, dedicated index mapping and registry contents. Check real-model
   behavior on representative clear, ambiguous, mixed and unsupported inputs
   before selecting thresholds. Neither CLI tests nor a local fixture benchmark
   approves those thresholds for the whole article catalogue.
7. Only then explicitly enable the background runner through the normal service
   configuration/deployment procedure. It opens its optional PG pool only when
   enabled and checks PG/table/index prerequisites in the background. Missing
   prerequisites are retried at a bounded interval; no model/index is created.
   The approved runner may embed already-reviewed definitions and create their
   immutable vector records in that pre-provisioned index, then write derived
   article projections using revision checks. This is distinct from authoring
   or automatically inventing definitions.

There is no inference, backfill, force-reclassification, index creation or model
activation flag in the registry CLI.

### Eventual updates and reclassification limits

- The runner traverses in bounded batches, with a 20-second batch deadline.
  VisitedCycle means catalogue traversal, not successful classification of every
  record. Processed/updated/skipped/assigned are distinct counters; updated can
  include an empty derived projection rather than a new accepted sense.
- Ineligible, stale or unsupported input can be skipped; unavailable providers or
  infrastructure do not silently mark a record as completed. Overlong records
  may be encountered again on later passes. There is no automatic chunking,
  truncation or language routing that turns unsupported input into a label.
- Only existing authored topics with reviewed active definitions are resolved.
  Missing definitions are not invented. Candidate lookup is scoped to the legacy
  topic and current definition revision IDs. Confidence/margin checks can abstain.
- Definition edits/retirements and model/threshold/profile changes are not
  synchronous rewrites of all articles. Reclassification depends on revisiting
  sources and passing current policy, definition and conditional-write checks.
  Existing results can be unchanged, skipped or temporarily unavailable. This
  CLI provides no job-completion or immediate reader-refresh guarantee.
- Use a separately versioned index when changing model/dimensions. Do not reuse
  vectors from another model or treat mapping compatibility as model quality.
  Keep rollback infrastructure until separately approved retirement.
- Disabling the worker stops new processing; it does not delete stored
  projections, roll back definitions, restore an old index, or itself guarantee
  what a reader will display. Reader eligibility, revision and signature gates
  remain independent requirements. Original content, author labels, URLs and
  follows must remain unchanged.
- Check actual current source/definition bindings and reader outputs before
  claiming completion. This workflow makes no production, indexing, traffic,
  registration, paid-customer or revenue claim.


## Verification and rollback

Unit checks:

    go test ./microservices/the_monkeys_blog/cmd/topic-senses
    go test ./common/topicsemantics

The CLI tests use dependency injection and SQL mocks, not a live application DB.
Core embedding tests use controlled vectors, not evidence of real model quality.

Before enabling a background classifier, separately verify current definition IDs,
taxonomy versions, definition vectors and pinned model/dimensions. Public
assignments still require current source revision and eligibility checks.

Rollback a definition change by applying reviewed previous text with the current
expected_version (a new managed version), or retire it explicitly with active=false.
Do not delete/recreate legacy topics, change their IDs/follows, or rewrite authors'
labels. Definition management does not itself backfill or rewrite article metadata.

Exit status: 0 for successful help/dry-run/mapping/apply; 2 for invalid arguments,
manifests or mapping inputs; 1 for configuration loading, registry connection,
preflight, write, cancellation or output errors.


## Topics page connection and release configuration

The frontend retains verified `topic_senses` in public metadata. Topics Explore
search can show populated meaning choices (for example, two meanings of one
literal topic) and opens the existing `/topics/<topic>?sense=<sense>` view. The
unqualified topic still includes every eligible article carrying its original
label, including articles for which the model abstained. Empty meanings never
become links. No names, example topic IDs or classifications are hardcoded into
the frontend. The existing author autocomplete still accepts new multiword
topics, which the normal publishing flow creates under General.

A meaning's category is separate derived information; it does not rewrite the
legacy topic category, author tags, follow identity, article text or URL. Topics
without reviewed definitions keep their existing behavior. Adding the model is
not an automatic taxonomy for every word in the database.

Deploy the backend migration and application first with the worker disabled.
The frontend can be released independently: absent or invalid meaning metadata
falls back to the existing literal topic flow. Enable enrichment only after the
operator steps above and the following configuration have been verified:

- `TOPIC_SEMANTICS_PUBLIC_API_URL`: the matching anonymous `/api/v2` service,
  reachable from the worker and not a crawler-privileged or authenticated URL.
- `TOPIC_SEMANTICS_EMBEDDING_BASE_URL`: the protected model service origin;
  it may run on a different server. Do not expose the local test facade publicly.
- `TOPIC_SEMANTICS_SIGNING_KEY`: a private stable key of at least 32 bytes.
  Keep it in service secrets, never in frontend environment variables.
- `TOPIC_SEMANTICS_DB_SSLMODE`: require/verify database TLS in production.
- `TOPIC_SEMANTICS_INDEX`: the separately provisioned definition write alias,
  never the article alias. Pin its model metadata and dimensions.
- `TOPIC_SEMANTICS_MODEL_ID`, `TOPIC_SEMANTICS_INFERENCE_ENDPOINT`, and
  `TOPIC_SEMANTICS_DIMENSIONS`: the exact verified provider identity; the local
  English test uses pinned MiniLM (384 dimensions), not an E5 model despite
  the test endpoint's historical name.
- `TOPIC_SEMANTICS_MIN_SIMILARITY` and `TOPIC_SEMANTICS_MIN_MARGIN`:
  explicitly reviewed thresholds. The local .35/.08 values are test settings,
  not a validated production-wide quality promise.
- `TOPIC_SEMANTICS_INTERVAL_SECONDS` and `TOPIC_SEMANTICS_BATCH_SIZE`:
  bounded background work; start conservatively for the server's resources.
- `TOPIC_SEMANTICS_ENABLED=true`: only after these prerequisites pass.

No new frontend semantic-service key is required. Existing API URLs must point
to the matching backend. The editor retains the existing WebSocket token flow;
older gateways returning 404 can use browser-managed HttpOnly cookies only when
an explicit ws(s) endpoint has the same hostname as the page. Configure the
existing `NEXT_PUBLIC_WSS_URL_V2` accordingly. A different hostname needs the
supported token path. Authentication errors do not trigger the fallback.

Verify after deployment: the normal anonymous metadata response, populated
meaning links, AI/fashion article isolation, generic topic fallback, mobile
wrapping, an older article, and ordinary new-topic publishing. Do not treat
successful local tests as production deployment, Google indexing or traffic.
