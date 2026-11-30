# Semantic topic discovery

## Purpose and scope

Separate different meanings of the same author-entered topic using article context, and expose useful populated topics/categories without changing author content or breaking publishing. Examples include AI models and fashion models. Topic popularity is not a reason to add a hardcoded product route.

The author registry in PostgreSQL remains the source of topic identity. Existing topic IDs, descriptions, follows and the asynchronous creation of new multiword topics under General remain unchanged. Meaning belongs to an article/topic association; an ambiguous word cannot be globally moved into one category.

## Chosen approach

Add versioned sense definitions linked to existing PostgreSQL topic IDs, and a separate Elasticsearch index for definition vectors, accessed through a pre-provisioned write alias. Use one explicitly configured Elasticsearch-compatible text-embedding endpoint with a pinned model identity and dimensions. The operator may use native Elasticsearch inference or a separate protected model service; Elasticsearch remains the vector store. The authorized local option is an English-only CPU ONNX helper, not production activation. Do not add another vector database or silently download/run a model. Classification runs away from publishing and can abstain when context is missing or competing senses are too close.

Alternatives considered: overwriting the original topic/category would lose ambiguity and follow identity; a separate vector database would add another service without a demonstrated need; global keyword replacement would change author intent. Those approaches are excluded.

## Data and safety

- Additive registry records contain stable sense ID, legacy topic ID, sense slug, display label, category, definition and taxonomy version. Definition updates use optimistic concurrency and keep source topic rows intact.
- Derived article metadata contains the source revision fingerprint, model/taxonomy identity and accepted senses. It is not article text and never changes ownership, dates, canonical URL or original tags.
- Classify only currently eligible anonymous public content. Recheck eligibility and source revision before any compare-and-set metadata write; a concurrent edit or visibility change must reject the stale update.
- Public reads expose an assignment only when its revision matches current safe source data. Private, unavailable, draft, scheduled, archived or moderated entries remain excluded.
- Reject nonfinite/zero/dimension-mismatched vectors and incompatible model versions. A cosine similarity is not a calibrated probability. Low confidence or a narrow margin yields unresolved rather than a forced category.
- Optional infrastructure failures must not block publishing, erase tags or turn valid existing articles into errors. The existing public discovery path remains usable.

## Operation

A bounded background reconciliation/backfill path handles old and future eligible articles. Dry-run is the default for maintenance tools. Source updates are optimistic and idempotent; only derived metadata is written. Production activation requires verified Elasticsearch connectivity/version, index mapping, configured inference model, acceptable resource cost and a reviewed relevance benchmark. Tests using controlled embeddings prove contracts, not real-model quality.

Existing literal topic URLs keep their meaning. Explicit sense/category selection uses existing topic pages and components, without adding a route per trend. Only populated verified assignments appear in public discovery. Author autocomplete always keeps the full registry.

## Verification and delivery

Test migrations against isolated PostgreSQL schemas while preserving original topic/follow data; test inference and vector adapters using controlled HTTP fixtures; test AI/fashion separation, ambiguity, stale revisions, private data exclusion, outages and disabled fallback. Verify integration locally and in the visible browser. Commit and push using GorillaGigabytes; the owner creates/merges subsequent PRs unless explicitly requesting otherwise.

Organization work is separately preserved. Production discovery release has already passed all 19 pages/439 article identities. Google inspection still predates that release; implementation, deployment, indexing and actual search-click growth remain separate outcomes.

## Reviewed implementation details

Public projections are server-signed and bound to the article identity and current source revision. Normal author writes cannot supply trusted semantic fields, and normal body responses do not expose internal projections. Registry definition changes propagate on background reconciliation, not a PostgreSQL lookup on each reader request. Existing literal topics remain available while optional meanings are absent or unresolved.

The model input is the authored title, first paragraph and topics, not a rewritten article. The full authored blocks/tags participate in freshness checks even if the model uses a smaller context. The current local English model rejects inputs over 256 tokens; overlong/unsupported articles stay unresolved without truncation or publication failures. Private source context is not sent to the model. Anonymous current-policy checks identify as maintenance traffic and do not record reader activity.
