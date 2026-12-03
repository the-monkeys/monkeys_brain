# Deploy the complete semantic feature to dev, then production

This release adds the missing private Linux amd64 model container. The blog
service calls it; the model does not run inside the blog or AI-engine container.
The model image includes the pinned assets, verifies them at startup, runs one
inference worker, and makes no runtime model downloads. PostgreSQL remains on
the server using the existing application connection. Existing Elasticsearch,
MinIO, queue, content and volumes stay in place.

## 1. Release images and deployment files

After owner review/merge, wait for BOTH the existing backend image workflow and
the new **Build and verify topic embedding image** workflow to succeed. A PR
build verifies the model image but does not publish it. The new registry image is:

```text
ghcr.io/the-monkeys/monkeys-topic-embeddings
```

Pin its verified published digest in the private environment. Use the matching
new blog image, which now contains the `topic-senses` administration executable.
The previous pulled blog images do not contain that new executable.

Update the release's migration files and Compose definitions. Both the root
`docker-compose.yml` and the workflow-generated `docker-compose.registry.yml`
now contain `the_monkeys_embeddings` and the blog's private model network.
Development uses the existing single root Compose file; there is no additional
semantic Compose file.
For a custom server Compose file, merge that model service/private blog network
into the existing file; pulling images does not update Compose files. Preserve
the server's existing infrastructure and host PostgreSQL connection. Do not replace production infrastructure with the development PostgreSQL
container definition.
Take backups and record current image pins/configuration before changes.

The repository migration runner bind-mounts `./schema:/migrations`: pulling
application images does NOT update a server's bind-mounted schema files. If your
existing `compose up` runs migrations automatically, first provide this release's
reviewed schema files to that job. Preserve its actual server PostgreSQL host,
port and TLS configuration. Do not copy root Compose's local-only database
container dependency or hard-coded `sslmode=disable` into production.

Confirm the Intel Linux host supports the pinned model's CPU execution path;
the asset is AVX2-optimized. This image is built/tested for Linux amd64.

## 2. Private dev environment

Keep all existing application environment settings, including PostgreSQL and
Elasticsearch authentication. Add the following to the private server `.env`;
replace the angle-bracket fields with actual deployment values:

```dotenv
TOPIC_EMBEDDINGS_IMAGE=ghcr.io/the-monkeys/monkeys-topic-embeddings@sha256:<verified-digest>
TOPIC_SEMANTICS_ENABLED=true
TOPIC_SEMANTICS_INDEX=monkeys-topic-definitions-minilm-v1
TOPIC_SEMANTICS_EMBEDDING_BASE_URL=http://the_monkeys_embeddings:19259
TOPIC_SEMANTICS_INFERENCE_ENDPOINT=monkeys-topic-minilm-v1
TOPIC_SEMANTICS_MODEL_ID=sentence-transformers/all-MiniLM-L6-v2@1110a243fdf4706b3f48f1d95db1a4f5529b4d41+onnx-quint8-avx2-mean-l2-max256-plain-v1
TOPIC_SEMANTICS_DIMENSIONS=384
TOPIC_SEMANTICS_MIN_SIMILARITY=0.35
TOPIC_SEMANTICS_MIN_MARGIN=0.08
TOPIC_SEMANTICS_INTERVAL_SECONDS=60
TOPIC_SEMANTICS_BATCH_SIZE=25
TOPIC_SEMANTICS_DB_SSLMODE=<actual-server-PostgreSQL-TLS-mode>
TOPIC_SEMANTICS_PUBLIC_API_URL=<dev-anonymous-gateway-origin>/api/v2
TOPIC_SEMANTICS_SIGNING_KEY=<privately-generated-stable-secret>
```

The two cutoffs above are explicit DEV trial settings, not production-approved
accuracy values. Dev is where you test their results on representative content.
The pinned model is English, rejects inputs above 256 tokens, and has known
mixed-topic limitations. Existing topics with no reviewed definitions continue
literal browsing; the worker does not automatically invent their meanings.

Generate a separate high-entropy signing key privately (for example 32 random
bytes represented as 64 hexadecimal characters), retain it across blog instances,
and never put it in Git, chat or frontend configuration. Select DB TLS based on
the real server connection; Docker versus host installation does not decide TLS.

## 3. Use the existing Compose project and files

For development, use the existing single root `docker-compose.yml` and private
`.env` in the repository directory. No extra `-f` file or profile is required:

```bash
docker compose config --quiet
docker compose config --services
docker compose up -d
```

`the_monkeys_embeddings` is part of that normal service set. Its container starts
with the stack; `TOPIC_SEMANTICS_ENABLED` controls whether the blog worker classifies
articles. For the service-scoped commands below, `dc` simply means the same command:

```bash
dc() { docker compose "$@"; }
```

Keep the existing project name and private environment. The workflow's existing
registry deployment artifact also contains the model and uses the same
`the_monkeys_user` service key as root Compose. If production uses a customized
single image-based file, update that file's model service and private blog network
while preserving its host PostgreSQL and other existing services. Pulling images
alone does not change Compose definitions.

The blog retains its application network and gains `topic-model-private`. The
model has no host port or public reverse-proxy route; its network is internal.

The blog keeps its existing startup dependencies and does not wait for the model
to become healthy; an unavailable model must not block ordinary publishing or
literal reads. Its optional worker retries missing prerequisites in the background.

The model has a 256 MiB memory/swap cap, one CPU quota and a process limit. These
are resource limits, not a throughput promise. Measure on the actual dev server
before changing them. There is one loaded model instance, with one inference
worker and bounded request/connection counts.

## 4. Migrations and dedicated definition index

Inspect the existing PostgreSQL migration ledger. Apply only the reviewed
outstanding migrations through your existing server migration process, including
`000027_topic_senses.up.sql`. This release has no `000026`; do not force a dirty
ledger or replay the initial schema. Verify original topics, categories and
follows remain intact.

Pull the matching image pins, then generate the new definition mapping using the
packaged operator binary. Choose replica count for the real cluster (0 is valid
for a disposable/single-node dev fixture; production topology decides durability):

```bash
dc pull the_monkeys_embeddings the_monkeys_blog
dc run --rm --no-deps --entrypoint topic-senses \
  the_monkeys_blog --mapping --shards 1 --replicas 0 > topic-definition-mapping.json
```

This prints JSON only and does not connect to DB/ES. Review the mapping, including
the exact model metadata, strict 384D cosine HNSW field and write alias.

Using your existing privately authenticated Elasticsearch operator context:

1. Confirm both `monkeys-topic-definitions-minilm-v1` and backing name
   `monkeys-topic-definitions-minilm-v1-000001` are absent for INITIAL installation.
2. PUT the generated JSON as the creation body for the backing name. Keep the
   generated `aliases`, `settings` and `mappings` intact. Do not create a physical
   index whose name equals the intended alias. If either name already exists,
   inspect/validate it rather than recreate, overwrite or delete it.
3. Re-read the actual mapping and alias: one backing index with the write alias,
   the matching immutable model identity and 384 dimensions.

This is a new definition index, separate from `the_monkeys_blogs`. Topics,
categories and follows remain authoritative in PostgreSQL. No article reindex,
alias swap or republish is required.

## 5. Reviewed topic meanings

Read the actual DEV topic IDs from PostgreSQL, prepare the reviewed definitions
using [the manifest contract](topic-semantics-operations.md), and dry-run first:

```bash
dc run --rm -T --no-deps --entrypoint topic-senses \
  the_monkeys_blog --manifest - < reviewed-definitions.json
dc run --rm -T --no-deps --entrypoint topic-senses \
  the_monkeys_blog --manifest - --apply < reviewed-single-definition.json
```

Apply accepts exactly ONE definition per invocation/transaction and checks the
existing topic and optimistic version. Do not copy fixture topic IDs into dev or
production. All active meanings of one topic need the same reviewed taxonomy
version. The worker embeds those definitions; the operator CLI does not.

The existing operator CLI intentionally requires TLS for a non-loopback
PostgreSQL address. Therefore the container-to-server `--apply` command above
needs a working TLS connection, even if the dev worker uses a different permitted
mode. For an isolated non-TLS dev database, run the packaged Linux CLI on the host
with the existing protected environment-loading process, set
`TOPIC_SENSES_CONFIG_MODE=environment`, and use an explicit loopback database
address. The CLI also supports a Linux host-network container with that
loopback configuration. Preserve this guard; do not disable it to reach a remote
plaintext database. Mapping and offline dry runs make no database connection.

## 6. Start the enabled feature

Start only the new model, then confirm its actual readiness from inside that
container before recreating the blog service:

```bash
dc up -d --no-deps --no-build --wait --wait-timeout 90 the_monkeys_embeddings
dc exec -T the_monkeys_embeddings python -c \
  "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:19259/healthz', timeout=3).read().decode())"
dc up -d --no-deps --no-build --force-recreate the_monkeys_blog
dc ps the_monkeys_embeddings the_monkeys_blog
dc logs --since 10m --tail 100 the_monkeys_embeddings the_monkeys_blog
```

The worker immediately attempts a bounded first cycle, then repeats at the
configured interval. Inspect actual `topic enrichment batch` counters and
`available=true`; a running blog or healthy model alone does not establish that
the DB, alias, definitions and anonymous gateway route are all working.

Verify clear articles receive the intended meanings, unclear articles abstain,
private/restricted articles remain unclassified, and full authored text, tags,
ownership and publication state stay intact. Test ordinary first-click publishing
with a newly authored topic, auth, media and literal topic fallback as well.
Do not count classifier maintenance requests as human visits or registrations.

## 7. Promote the verified setup

After dev verification, use the SAME model/blog image digests on production, with
production's own private environment, PostgreSQL TLS, API origin and real topic
IDs. Review/calibrate the two quality cutoffs before production activation; the
dev trial settings are not a measured guarantee. Repeat preservation and privacy
checks against production. No dev/prod deployment is performed by this document.

For rollback, set `TOPIC_SEMANTICS_ENABLED=false` in the existing private `.env`,
recreate only the blog, and verify its actual flag before stopping the model:

```bash
dc up -d --no-deps --no-build --force-recreate the_monkeys_blog
dc exec -T the_monkeys_blog sh -c 'test "$TOPIC_SEMANTICS_ENABLED" = false'
dc stop the_monkeys_embeddings
```

No rollback Compose override is needed. Restore previous application image pins
if required. The flag stays false on subsequent starts until explicitly enabled.
Keep additive DB rows, the separate index and authored data; do not delete
volumes, rewrite article content or run whole-stack `down`.
