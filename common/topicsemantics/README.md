# Topic semantics core

This package proposes discovery senses. It does not store data, change author tags,
create legacy topics, perform publishing, load configuration, or establish access
rights. A SHA-256 fingerprint is a revision identity, never an embedding.

## Integration

1. Map an active registry row into SenseDefinition:
   ID = registry UUID, LegacyTopicID = TopicID, Slug = SenseSlug,
   Label = DisplayLabel, Definition = Definition, Category and TaxonomyVersion unchanged.
2. Construct NewESInference(ESConfig) for an **existing** text_embedding endpoint,
   with a pinned ModelSpec and the caller's transport/auth configuration.
3. EmbedSenseDefinitions embeds one batch of controlled definitions; persist
   vectors with the definition fingerprint, model ID and dimensions.
4. For a currently eligible public article call EmbedArticle once. It returns
   a normalized Embedding and the article fingerprint.
5. Parent-owned kNN code filters by that model, the legacy topic ID and the exact
   current definition revision IDs. Map its raw cosine similarities into Candidate.
6. SelectCandidates(article, model, candidates, thresholds) makes no I/O. It returns
   ranked candidates, SelectedSenseID or Abstained+Reason. Candidate scores must be
   raw cosine [-1,1], not the shifted Elasticsearch _score. Negative scores become
   zero. Confidence means similarity, **not calibrated probability**.
7. Before persisting or exposing an assignment, recheck current public eligibility,
   article fingerprint and current active definition revisions. Public API metadata
   must preserve the exact original authored topic_label and enforce its own wire
   bounds. This core never generates that public metadata.

Classify is the in-memory alternative using cached EmbeddedSense vectors. It uses
the same EmbedArticle and SelectCandidates paths, not a separate selection policy.
Selection requires one LegacyTopicID scope and one TaxonomyVersion; it cannot
prove that rows are still current in PostgreSQL. A zero LegacyTopicID is supported
only for internal derived-only definitions, not a fabricated legacy follow target.

## Bounds and behavior

- Context title/summary/tags encode to at most 8,192 UTF-8 bytes; oversized input
  is rejected, never silently truncated. Original strings are not rewritten.
- Article tags are a sorted exact set for fingerprints/inference; caller slices
  and authored records are not modified.
- At most 64 definition inputs per helper call; ESConfig.MaxBatch defaults to 16
  and can be set from 1 through 64. Larger registries are chunked by the caller.
- At most 4,096 dimensions; every vector must be finite and nonzero and is copied
  into unit length without overflow/underflow.
- At most 4,096 candidates, returning at most ten. Thresholds are required:
  0 < MinConfidence <= 1 and 0 < MinMargin <= 1. No preset threshold claims quality.
- One deadline covers endpoint metadata GET plus inference POST: default 5 seconds,
  configurable up to 30 seconds, shortened by the caller's context.
- No application retries or redirects. Bodies are limited to 4 MiB. Duplicate JSON
  keys, null/nonfinite components, count/dimension errors and wrong response kinds
  fail closed.
- An exact model_id/task/endpoint check precedes every inference POST. Dimensions
  in endpoint metadata, when supplied, must match. Response vectors must match
  the pin. The operator must pin immutable model weights and task settings:
  this API cannot attest remote weights or eliminate endpoint-reconfiguration races.
- Optional InputType is sent only when configured. Use a provider-supported value
  consistently; empty uses the endpoint's task settings.
- Typed errors support errors.Is with ErrDisabled, ErrUnavailable, ErrInvalidInput,
  ErrInvalidResponse, ErrModelMismatch, ErrInvalidVector and ErrIneligible.
  Context cancellation/deadline remains detectable; upstream text/credentials are
  excluded from returned errors.

## Verification scope

Tests use httptest servers and transparent hand-selected vectors to verify protocol,
privacy, validation, pinning, normalization, fingerprints and abstention mechanics.
They do not measure a real model's semantic quality or prove production endpoint,
model, capacity or license readiness. No live cluster call is needed.

Protocol references:
- https://www.elastic.co/docs/api/elasticsearch/v8/operation/operation-inference-get
- https://www.elastic.co/docs/api/elasticsearch/v8/operation/operation-inference-text-embedding
