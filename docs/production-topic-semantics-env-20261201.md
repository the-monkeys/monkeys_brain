# Production topic-semantic configuration — 1 December 2026

Update, 3 December: the missing private model container is now delivered by the
follow-up change. Use [the enabled container deployment guide](deploy-semantic-container-20261203.md)
for that provider and its exact Compose settings. The historical provisioning
gap below describes the original release; quality cutoffs still require review.

## What enabling the flag does

These are private backend settings used by the blog service. Setting enabled=true
starts an optional background classifier; it does not install a model, create an
inference endpoint, migrate PostgreSQL, create the vector index or write reviewed
definitions. Those prerequisites must already exist. Ordinary publishing and
literal topic browsing work with enabled=false.

Production PostgreSQL is installed on the server, outside Docker. The worker
reuses POSTGRESQL_PRIMARY_DB_DB_HOST/PORT/NAME/USERNAME/PASSWORD from the existing
backend configuration. Keep the actual production values. Docker container
localhost is not the PostgreSQL host. No PostgreSQL container needs to be started,
recreated, migrated from Docker, or deleted for this release.

## Configuration values for the pinned MiniLM implementation

This is an implementation profile, not proof that these resources already exist
in production. Keep enabled=false until the deployment-specific fields and the
quality review below are complete.

| Variable | Value and meaning |
| --- | --- |
| TOPIC_SEMANTICS_ENABLED | false during setup; true only after the checks below. |
| TOPIC_SEMANTICS_INDEX | Proposed write alias: monkeys-topic-definitions-minilm-v1. Provision its backing index and alias first. It is separate from the article index. |
| TOPIC_SEMANTICS_INFERENCE_ENDPOINT | The ID registered at the actual provider. Proposed ID: monkeys-topic-minilm-v1. Naming it here does not create it. |
| TOPIC_SEMANTICS_MODEL_ID | The exact immutable model/preprocessing identity below. The provider must report the same ID. |
| TOPIC_SEMANTICS_DIMENSIONS | 384 for this exact model. |
| TOPIC_SEMANTICS_MIN_SIMILARITY | 0.35 was a local trial value, not a production-approved cutoff. It is a cosine similarity threshold, not a 35% probability. |
| TOPIC_SEMANTICS_MIN_MARGIN | 0.08 was a local trial value, not a production-approved cutoff. The winning meaning must beat the next meaning for the same topic by at least this amount. |
| TOPIC_SEMANTICS_INTERVAL_SECONDS | 60: one bounded worker cycle every 60 seconds, with an immediate first cycle. |
| TOPIC_SEMANTICS_BATCH_SIZE | 25: current example value, valid range 1..100. Each batch has a 20-second deadline; measure capacity before increasing it. |
| TOPIC_SEMANTICS_DB_SSLMODE | Match the real PostgreSQL TLS setup. The example/default is require. Use verify-full only with the corresponding trusted CA/hostname setup. A server without TLS cannot accept require. |
| TOPIC_SEMANTICS_PUBLIC_API_URL | The existing ordinary anonymous gateway API base ending /api/v2. For a same-origin production API this is https://monkeys.com.co/api/v2; confirm the actual route from the blog container. |
| TOPIC_SEMANTICS_EMBEDDING_BASE_URL | Actual private model-service origin, without an inference path. Leave empty only when using a verified native Elasticsearch inference endpoint. This is not known until the production provider is provisioned. |
| TOPIC_SEMANTICS_SIGNING_KEY | Generate a separate private high-entropy key once, e.g. 32 random bytes encoded as 64 hex characters. Keep it stable across blog instances. Do not use a public example, JWT secret, or frontend NEXT_PUBLIC variable. |

Exact model identity:

```text
sentence-transformers/all-MiniLM-L6-v2@1110a243fdf4706b3f48f1d95db1a4f5529b4d41+onnx-quint8-avx2-mean-l2-max256-plain-v1
```

This is the English all-MiniLM-L6-v2 model with the pinned quantized AVX2 ONNX
asset, attention-mask mean pooling and L2 normalization, and a 256-token limit.
A different model requires its own identity, compatible dimensions, definition
vectors/index, and quality evaluation. The local endpoint name monkeys-local-e5
is a historical compatibility name, not evidence that the active model is E5.

Check PostgreSQL TLS through the existing authorized SQL connection with
`SHOW ssl;`; do not infer TLS support from whether PostgreSQL is containerized.
The client connection must also be verified from the actual blog service.

## What the two checks mean

1. **Inference check: can the model turn text into its expected numerical form?**
   From the blog service's network context, send a short synthetic sentence to
   the provider. Metadata must identify the configured endpoint and exact model;
   the response must contain one finite, nonzero, 384-number vector per input.
   Merely seeing HTTP 200 or a healthy container is insufficient.
2. **Classification check: does the application choose the right meaning?**
   With reviewed definitions for the real production topic IDs, test examples
   whose meaning is known. For example, an article about training a neural model
   should select the AI meaning of model; one about a runway should select the
   fashion meaning. An unclear or mixed example should remain unresolved rather
   than receive a forced label. Check a representative sample, including content
   outside the English model's intended scope. Verify that private/restricted
   articles are never sent for classification and authored content stays intact.

Similarity is how close the article vector is to a meaning's definition vector.
Margin is the difference between the best and second-best score for that topic.
Higher cutoffs make acceptance stricter; they can also leave more articles
unresolved. One numerical score is not a calibrated probability of correctness.

The checked-in local benchmark used only handwritten synthetic English examples.
Its 0.35/0.08 settings do not establish production precision; mixed-topic inputs
remain a known limitation. There is currently no evidence-backed pair of
production cutoffs to recommend as automatically safe for the whole catalogue.

## Required before true

- Apply the additive topic_senses migration through the existing server PostgreSQL
  migration process, after checking schema_migrations and the outstanding set.
- Provision a production inference provider. Neither these PRs nor the existing
  AI-engine container supplies a production semantic embedding service.
- Create the dedicated, strictly mapped 384-dimensional definition index and
  write alias with matching model metadata.
- Add reviewed meaning definitions using real production topic IDs. Existing
  topics/categories/follows remain unchanged; definitions are not auto-generated.
- Privately set the provider origin, endpoint, signing key and correct DB TLS
  mode; verify connectivity from the actual blog container.
- Complete the inference and classification checks and approve the two cutoffs.
- Set enabled=true, recreate only the blog container using the existing production
  Compose setup, and inspect actual batch counters and resulting public meanings.

The missing production provider and uncalibrated quality cutoffs are remaining
activation work, not values that can honestly be filled in by guessing. Keep the
flag false while delivering the ordinary publishing/discovery fixes. See the full
[deployment runbook](deployment-user-journeys-model-20261201.md) for index creation,
definition management, model contracts and rollback.
