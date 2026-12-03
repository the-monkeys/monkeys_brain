# Production deployment: user journeys and semantic topics — 1 December 2026

Update, 3 December: a follow-up change supplies the missing model image, private
Compose service and packaged operator CLI. Follow [the enabled container guide](deploy-semantic-container-20261203.md)
for that deployment. The original release's missing-artifact statements below
are historical; its storage-preservation requirements remain applicable.

This is an operator runbook for the current release source, not a record of a
production deployment. No production credentials, database writes, model downloads,
or infrastructure changes were used to prepare it. Codex raises the backend and frontend PRs; the owner reviews and merges them. Keep the paid-organizations stash outside this release.

## Existing production workflow confirmed by the owner

Production uses Docker Compose on a server/VM, the existing `.env`, and images
built by GitHub Actions after PR merge. Production PostgreSQL runs directly on the server, outside Docker. Preserve its
existing host connection and data directory. Keep the existing Elasticsearch and
MinIO deployments and persistent data unchanged. Local QA used a restored Docker
PostgreSQL fixture; that is not the production topology.

1. Review and merge the paired PRs when ready. Both use `bump:minor` for their
   additive functionality. The existing version-bump workflow owns release tags;
   do not create a release tag from an unmerged feature branch.
2. Wait for the relevant GitHub Actions image builds on the merged commits to
   succeed. Backend images use `ghcr.io/the-monkeys/monkeys-<service>`; the
   frontend image is `ghcr.io/the-monkeys/the_monkeys`. Verify the service's
   actual image name in the production Compose configuration.
3. Record the currently running image IDs/digests for rollback. Pull the new
   images using the same production project, Compose files, and `.env`. Prefer
   verified digests in the existing production override. A successful PR build
   alone does not mean the production `latest` image was published.
4. Follow the application-service order below. Leave server-hosted PostgreSQL and its data
   directory unchanged; retain the existing search, object-storage and queue deployments. Do not copy local QA
   `.env` values, test DNS, Mailpit routing, credentials, or image tags to production.
5. First verify ordinary publishing and public discovery with semantic processing
   disabled. Provision and validate the production model before optional activation.

## Storage ownership: topics have not moved to Elasticsearch

| Data | Authoritative store and release behavior |
| --- | --- |
| Topic identity, description, category, optional creator | Existing PostgreSQL `topics`; IDs and rows stay in place. |
| User topic follows | Existing PostgreSQL `user_interest`, referencing `topics.id`; no migration or replacement follows. |
| Reviewed meanings | New PostgreSQL `topic_senses`, referencing the existing `topics.id`. Its `category` describes a meaning and does not change `topics.category`. |
| Article content, authored tags and publication state | Existing article Elasticsearch index/alias `the_monkeys_blogs`; semantic processing does not rewrite them. |
| Definition embeddings | A new, dedicated Elasticsearch backing index and write alias, separate from articles. |
| Derived article assignments | Signed `topic_semantics` within existing article documents; the public API exposes eligible, revision-matching, verified values as `topic_senses`. |

The users service still reads categories from `topics`. The existing publishing
consumer still creates previously unseen authored tags under **General**. There
is no automatic migration of every topic into a new taxonomy and no automatic
generation of reviewed definitions. Topics with no definitions retain literal
topic behavior. Duplicate/ambiguous legacy topic identities can cause abstention;
do not merge/delete those rows to force classification.

Evidence: `schema/000001_intital_relation_setup.up.sql` (topics and follows),
`schema/000027_topic_senses.up.sql`, users `internal/database/database.go`,
`internal/consumer/consumer.go`, blog `internal/topicenrichment/sql_registry.go`,
`internal/database/topic_semantics_storage.go`, and `common/topicvectors/index.go`.

## Release order and preservation gate

1. Record the exact backend/frontend release commits and resulting image digests,
   deployed versions, private configuration, and rollback images. Confirm backups
   of PostgreSQL, Elasticsearch and the existing content/object storage are
   restorable. Retain source snapshots of topic IDs/categories/owners/follows and
   article IDs/content/tags/ownership/publication/URLs for later comparison.
2. Keep `TOPIC_SEMANTICS_ENABLED=false` in the actual blog-service environment.
   Ordinary publishing and literal topic browsing do not require a model.
3. Inspect the migration ledger and apply only the reviewed outstanding schema
   migrations through the deployment's protected migration job. The semantic
   addition is `schema/000027_topic_senses.up.sql`; it creates one table and one
   index, and seeds/rewrites no legacy topics. It must run before activation.
4. Deploy the matching discussions service before the matching gateway for the
   additive public-catalog RPC; deploy the fixed groups service and blog before the matching gateway for publication readiness. Deploy any other services changed by
   the release, with semantic processing still disabled. Preserve existing user,
   auth, storage, queue and infrastructure deployments and their persistent data.
5. Deploy the tested frontend with its existing production API/site/WebSocket
   origins. It handles absent meaning metadata through literal topic fallback.
   No model key or semantic signing secret belongs in frontend configuration.
   The gateway must precede the frontend: its authenticated publication-readiness
   endpoint confirms the actual Publish grant after asynchronous draft creation.
   The frontend waits for the final saved document, freezes edits during submission
   and then checks this endpoint. Older gateways retain their existing authorization
   checks through a 404 fallback, but do not provide the new readiness guarantee.
6. Verify the ordinary user journeys below. The broader discovery changes need
   no model configuration; semantic activation is a separate, optional phase.
7. Provision and verify the model, dedicated index and reviewed definitions below.
   Enable the worker only after all gates pass, then repeat the production checks.

For a deployment using the repository Compose service names, the service-scoped
restart shape is:

```sh
# Use the EXISTING production project name/files and release-pinned images.
docker compose up -d --no-deps the_monkeys_discussions
docker compose up -d --no-deps the_monkeys_groups
docker compose up -d --no-deps the_monkeys_blog
docker compose up -d --no-deps the_monkeys_gateway
docker compose ps the_monkeys_discussions the_monkeys_blog the_monkeys_gateway
```

These commands assume images are already built/pulled and pinned in the reviewed
production override; `--no-deps` deliberately assumes healthy existing dependencies.
They are not an infrastructure install or a substitute for checking readiness
between steps. Use the deployment's existing frontend service definition; the frontend repository names it `app`.

Do not run `scripts/deploy/deploy.sh` for this controlled rollout: it pulls main,
replaces configuration files and runs a whole-stack `down/up`. Do not run a volume
removal, database reset, initial-schema replay, reindex/alias swap, or article
republish to install this feature. Root Compose includes development-style
database TLS/security settings and is not evidence of a hardened production
configuration. The build workflow publishes on configured main/PR/manual/release
events; pushing a feature branch does not prove production images were published
or deployed. Select verified release digests rather than assuming `latest` is it.
The checked blog Dockerfile hard-codes `GOARCH=amd64` even though the workflow
advertises both amd64/arm64; use the verified Linux amd64 artifact for this guide.
An arm64 deployment requires separate image correction/verification.

### PostgreSQL migration checks

From the deployment's authorized SQL console, these are read-only checks:

```sql
SELECT version, dirty FROM schema_migrations;
SELECT to_regclass('public.topics'), to_regclass('public.user_interest'),
       to_regclass('public.topic_senses');
SELECT id, description, category, user_id FROM topics ORDER BY id;
```

Use the existing production migration process against the server-hosted
PostgreSQL connection. The repository's local Compose migration runner is not a
requirement to containerize PostgreSQL. Keep the production host, port, database,
credentials and TLS configuration; do not substitute the local `the_monkeys_db`
Docker hostname. Inspect the current ledger and complete outstanding migration
set before applying it; never use `force` to hide a dirty/mismatched ledger. This branch has no migration 000026; do not invent or replay one. Before
later integrating paid organizations, reconcile that work's migration numbering
with this semantic migration instead of silently overwriting a migration.

After applying, verify the table/constraint/index and that original topics and
follows match the backup. Leave the additive table in place on application rollback.

A field-by-field configuration profile and plain-language validation explanation
are in [production-topic-semantics-env-20261201.md](production-topic-semantics-env-20261201.md).

## Model provisioning: exact contract and missing production artifact

The application does **not** download a model, install Python, import an Elastic
trained model, create an inference endpoint, or enable an Elastic license.
`the_monkeys_ai_engine` is not wired as this embedding provider. Neither the
backend image nor the checked-in Compose file contains a production semantic
model service.

The reproducible local implementation is English MiniLM, not E5:

| Pin | Value |
| --- | --- |
| Repository | `sentence-transformers/all-MiniLM-L6-v2` |
| Immutable revision | `1110a243fdf4706b3f48f1d95db1a4f5529b4d41` |
| ONNX asset | `onnx/model_quint8_avx2.onnx` |
| Weight SHA-256 | `b941bf19f1f1283680f449fa6a7336bb5600bdcd5f84d10ddc5cd72218a0fd21` |
| Dimensions | 384 |
| Encoding | Attention-mask mean pooling, then L2 normalization; plain text with no E5 prefix |
| Input ceiling | 256 tokens including special tokens; reject overflow, never silently truncate |
| Preprocessing identity | `onnx-quint8-avx2-mean-l2-max256-plain-v1` |
| Full model ID | `sentence-transformers/all-MiniLM-L6-v2@1110a243fdf4706b3f48f1d95db1a4f5529b4d41+onnx-quint8-avx2-mean-l2-max256-plain-v1` |

`tools/local-topic-embeddings/model.lock.json` pins every selected asset's bytes
and SHA-256; `requirements.lock.txt` pins dependency versions. The existing
Windows **local test** preparation commands are:

```powershell
& ./tools/local-topic-embeddings/setup.ps1          # isolated venv + pinned downloads
& ./tools/local-topic-embeddings/setup.ps1 -Offline # verify retained assets/deps/tests
& ./tools/local-topic-embeddings/start.ps1          # hidden loopback test process
```

Setup writes under ignored `local/semantic-topic-model-20261130`; start serves
`127.0.0.1:19259` and re-verifies assets without downloading. These commands are
not a Linux production installation, managed production service, or public server.
Do not expose that unauthenticated test listener to the Internet. An endpoint
named `monkeys-local-e5` is only a historical local compatibility name.

For production choose and separately deliver **one** of these infrastructure paths:

1. A production-owned private inference service/image and managed lifecycle,
   carrying the verified MiniLM assets, dependency lock, preprocessing and limits
   above. Supply a protected HTTPS origin, trusted certificate, network access
   control, readiness checks, resource budget, restart policy and release digest.
   It must implement the GET/POST contract below. No such production deployment
   artifact is present in this release; it remains required before activation.
2. An independently provisioned native Elasticsearch `text_embedding` inference
   endpoint. Confirm the installed Elastic version, model import/provider support,
   inference license and capacity, immutable weights/task settings, and real
   response compatibility. Merely installing Elasticsearch does not install
   MiniLM. A different model/preprocessing needs its own pin, definition vectors,
   index and quality review; do not claim it reproduces the local MiniLM results.

For a separate origin set `TOPIC_SEMANTICS_EMBEDDING_BASE_URL` to the origin only
(no path/query/userinfo). Its transport forwards **no Elasticsearch credentials**
and the runtime has no separate bearer-token or client-certificate setting.
Use private network reachability or a separately configured trusted local proxy
if provider authentication requires it. For native ES leave this setting empty;
the existing ES transport/authentication is used. The worker must reach the
provider from its actual network namespace; container loopback is not host loopback.

The source adapter requires:

```text
GET  /_inference/text_embedding/<configured-endpoint-id>
POST /_inference/text_embedding/<configured-endpoint-id>
```

GET returns exactly one endpoint in `endpoints`, with matching `inference_id`,
`task_type: "text_embedding"`, nonempty `service`, and
`service_settings.model_id` equal to the configured immutable model ID.
`dimensions`/`embedding_size`, if present, must match 384 for this pin. POST accepts
`{"input":["A neural model learns from examples."]}` and returns one finite,
nonzero, 384-component embedding per input under
`text_embedding: [{"embedding": [...]}]`; a returned `model_id` must match.
The runtime sends no `input_type`, so default provider task settings must agree.

After privately supplying `MONKEYS_EMBEDDING_ORIGIN` and
`TOPIC_SEMANTICS_INFERENCE_ENDPOINT`, synthetic operator probes are:

```sh
curl --fail --silent --show-error --max-time 5 \
  "$MONKEYS_EMBEDDING_ORIGIN/_inference/text_embedding/$TOPIC_SEMANTICS_INFERENCE_ENDPOINT"
curl --fail --silent --show-error --max-time 5 \
  -H 'Content-Type: application/json' \
  --data '{"input":["A neural model learns from examples."]}' \
  "$MONKEYS_EMBEDDING_ORIGIN/_inference/text_embedding/$TOPIC_SEMANTICS_INFERENCE_ENDPOINT"
```

These are inference reads/computation, not provisioning. For authenticated native
ES use the authorized Elastic CLI/context rather than putting credentials into
these commands. Check identity, shape, dimensions and vector validity; HTTP 200
alone is insufficient. Test clear/ambiguous/mixed/overlong/unsupported-language
inputs. The local English fixture's .35 similarity/.08 margin are not approved
production thresholds; mixed-topic acceptance remains a known limitation.

## Dedicated definition index and reviewed PostgreSQL definitions

The tested integration uses Elasticsearch **8.16.1** and official `@elastic/cli`
**0.7.0**. The source is not a general certification of other cluster versions or
native inference providers. Verify production version/license/mapping support
before changing it; no cluster upgrade is required or performed by this runbook.

With the worker still disabled, privately configure the chosen model ID,
dimensions and a fresh definition alias, for example
`monkeys-topic-definitions-minilm-v1`. It must not be the article alias/index
family. From a release source checkout with Go available:

```sh
go run ./microservices/the_monkeys_blog/cmd/topic-senses --mapping --shards 1 --replicas 1 > topic-definition-mapping.json
```

This loads root configuration and prints JSON only; it makes no ES/DB call. The
body has a strict mapping, model/dimension/mapping-version metadata, a 384D indexed
cosine HNSW `vector`, typed topic/revision/model fields, and the configured alias
with `is_write_index:true`. Choose replica count for actual cluster topology;
the single-node disposable test used 0, which is not a production durability claim.

Choose backing name `<chosen-alias>-000001`. With the already installed official
CLI and its privately configured target context, the verified operation shapes
are (replace `elastic` with that installation's executable):

```sh
elastic stack es info --json
elastic stack es indices exists --index "$TOPIC_SEMANTICS_INDEX" --json
elastic stack es indices exists --index "$MONKEYS_DEFINITION_BACKING" --json
```

Both names must be absent before initial creation. Prepare
`topic-definition-create.json` by adding a top-level `"index"` property equal to
`MONKEYS_DEFINITION_BACKING` to the exact generated mapping body. Keep its
`aliases`, `settings`, `mappings` intact. Review that JSON, then provision only
the new index:

```sh
elastic stack es indices create --input-file topic-definition-create.json --json
elastic stack es indices get --index "$MONKEYS_DEFINITION_BACKING" --json
elastic stack es indices get --index "$TOPIC_SEMANTICS_INDEX" --json
```

Inspect the returned actual mapping and alias: exactly one backing index, correct
write alias, strict properties, HNSW/cosine/384 dimensions and exact model pin.
Do not create an index whose physical name equals the alias. The runtime writes
immutable definition documents using `require_alias=true` and `refresh=wait_for`;
it does not create this index or alias on startup. Missing aliases must fail.

Obtain real production topic IDs through authorized read-only SQL:

```sql
SELECT id, description, category, user_id FROM topics
WHERE lower(btrim(description)) = lower(btrim('model')) ORDER BY id;
SELECT id, topic_id, sense_slug, definition_version, taxonomy_version, active
FROM topic_senses ORDER BY topic_id, sense_slug;
```

`model` here is an illustrative lookup, not an approved taxonomy assignment.
Never copy local fixture IDs, invent topics, or change categories to match a
manifest. Review wording/identity and prepare JSON using the exact schema in
`docs/topic-semantics-operations.md`. All active meanings for one topic must have
the same reviewed `taxonomy_version`. Dry-run the full review, then apply exactly
one reviewed definition per transaction:

```sh
go run ./microservices/the_monkeys_blog/cmd/topic-senses --manifest reviewed-definitions.json
go run ./microservices/the_monkeys_blog/cmd/topic-senses --manifest reviewed-single-definition.json --apply
```

Dry-run is offline and returns `database_checked:false`. Apply verifies the real
topic and optimistic `expected_version` (`0` for create, current version for
update), preserves opaque sense IDs and returns a receipt. There is no bulk apply
or inference/backfill flag. Keep receipts and re-read versions after failures;
an output failure after commit is not a rollback. Apply does not embed definitions;
the enabled worker later embeds reviewed active definitions as needed.

## Activate and verify

Supply these in the actual blog service/operator private environment, not Git or
frontend public settings:

| Setting | Required value/gate |
| --- | --- |
| `TOPIC_SEMANTICS_ENABLED` | `false` until all provisioning checks pass; then `true` and recreate/restart blog. |
| `TOPIC_SEMANTICS_PUBLIC_API_URL` | Matching ordinary anonymous API base ending `/api/v2`; no privileged crawler URL or login cookies. |
| `TOPIC_SEMANTICS_EMBEDDING_BASE_URL` | Protected provider origin; empty only for verified native ES inference. |
| `TOPIC_SEMANTICS_SIGNING_KEY` | Stable private high-entropy secret at least 32 bytes, identical for all blog writers/readers; keep existing keys unchanged. |
| `TOPIC_SEMANTICS_DB_SSLMODE` | Production TLS mode (`require`, preferably appropriately verified TLS); blank means `require`. |
| `TOPIC_SEMANTICS_INDEX` | Verified dedicated definition write alias. |
| `TOPIC_SEMANTICS_MODEL_ID` | Exact immutable weights/preprocessing identity verified above. |
| `TOPIC_SEMANTICS_INFERENCE_ENDPOINT` | Exact provider endpoint ID. |
| `TOPIC_SEMANTICS_DIMENSIONS` | `384` for this exact MiniLM pin. |
| `TOPIC_SEMANTICS_MIN_SIMILARITY`, `TOPIC_SEMANTICS_MIN_MARGIN` | Explicit quality-reviewed values, each greater than 0 and at most 1. |
| `TOPIC_SEMANTICS_INTERVAL_SECONDS`, `TOPIC_SEMANTICS_BATCH_SIZE` | Explicit bounded settings: 30..86400 seconds and 1..100 sources; select for measured capacity. |

The source reads settings at startup. gRPC health alone does not prove enrichment:
the optional worker checks PostgreSQL/table/index prerequisites asynchronously
and retries missing prerequisites every 30 seconds. Inspect `topic enrichment
batch` counters (`processed`, `updated`, `assigned`, `skipped`, `cycle_visited`,
`available`) and actual outputs. A traversed cycle is not proof every article was
classified. Each batch has a 20-second deadline; metadata GET plus inference POST
share the runtime's 5-second provider deadline. Long/unsupported sources can be
skipped, and there is no automatic chunking or forced completion command.

Verify in production using owned/authorized content and anonymous browsers:

- Existing login, draft autosave, ordinary publication/read/edit, old article
  URLs and topic follows; newly authored multiword tags still appear under General.
- Ordinary `/api/v2` metadata exposes only valid eligible meanings. A meaning page
  isolates its assigned articles; the literal topic includes unresolved articles.
  Empty meanings do not become links. Check phone/tablet/desktop and long labels.
- Model unavailability does not stop normal publishing/reading or invent meanings;
  recovery resumes ordinary bounded worker processing.
- Private/group-only/draft/scheduled/archived/NSFW/unavailable content stays
  excluded; source-policy failures never authorize inference on private bodies.
- Public discussion catalogue, older discussion links, event/group pagination,
  canonical URLs and all advertised sitemaps preserve moderation and failures.
- Compare original topic/follow/article fields with the preserved baseline;
  assignments may add only derived semantic metadata.

Keep `NEXT_PUBLIC_LIVE_URL=https://monkeys.com.co` and existing matching API
origins. The V2 editor WebSocket base must resolve to `/api/v2`, not `/api/v1/v2`.
The narrow older-gateway 404 fallback requires an explicit same-host `ws(s)` URL
and browser-managed cookies; other hosts require the supported token path.
Existing `NEXTAUTH_SECRET` must remain compatible with the login JWT signer.

## Rollback without losing production data

1. Set `TOPIC_SEMANTICS_ENABLED=false` and recreate/restart blog to stop new work.
   Keep ordinary services, volumes, source content, topics, follows, definitions,
   dedicated index and signing key intact while investigating.
2. Restore the prior verified application/frontend image digests and compatible
   existing configuration if needed. Leave additive `topic_senses` deployed; do
   not run the down migration as an application rollback.
3. Disabling the worker does **not** remove existing signed assignments from reader
   output. If immediate removal of meaning UI is required, restore the prior
   frontend version without meaning presentation and verify actual output; use
   the prior verified backend release too if API suppression is required. Do not
   rotate/remove the signing secret as an improvised data cleanup.
4. Revert reviewed definition text via managed apply with the current expected
   version, or explicitly retire it with `active:false`. This creates a managed
   revision and does not synchronously remove every stored assignment; verify
   revisitation and public outputs before claiming retirement is fully visible.
5. Model changes require a separately versioned definition index and regenerated
   vectors. Retain old assets/index/configuration for rollback; do not move the
   article alias or overwrite vectors for a different model/dimension pin.

## Evidence boundaries and remaining operations

Local QA is recorded separately in `docs/verification/2026-11-30-semantic-topics-ui.md`
and the current release verification record. It is not production verification.
Production model hosting, actual Elastic license/version/capacity, migration ledger,
reviewed production definitions/thresholds, deployment digests and post-deployment
results remain operator checks until independently observed.

This runbook does not activate paid organizations or authorize outreach. Production
registered-user totals, net registrations, active/returning users, search clicks,
paying customers and revenue must remain separate verified measures. Unknown
production totals stay unknown; local QA accounts and sessions are excluded.

## Publishing race regression gate

The initial local UI publish on 1 December returned 401 twice at 05:14:01 UTC,
with a successful token refresh between the requests. The first draft-save
acknowledgement was logged at 05:14:28 UTC. Later API and UI requests returned 200.
A second newly written article with a new topic published on its first UI click
at 05:25:30 UTC. This does not make the initial failure harmless: publishing must
wait for persisted content and the owner's asynchronously created Publish grant.

Before release, exercise a freshly created article with delayed saves and delayed
permission creation. One publish click must wait and publish the full latest text.
Also test a disconnect, save failure, permission denial, and an autosave arriving
after publication. A late save must fail without changing the published document
or setting it back to draft. Test new topics without editing/deleting legacy topic
rows. Verify both normal public and group-only publication.
