# Semantic Topics Implementation Plan

Goal: separate topic meanings using article context without changing author content or the existing publishing flow.
Architecture: additive PostgreSQL definitions, a model-pinned Elasticsearch definition-vector index, optional background enrichment, and existing topic-page sense views.
Tech stack: existing Go services, database/sql PostgreSQL, Elasticsearch 8.x compatible dense_vector queries, existing Next/React components.
Spec: docs/superpowers/specs/2026-11-30-semantic-topics-design.md

## Constraints

Original checkouts only; organization changes stay safely preserved. Preserve topic IDs, author labels, follows, URLs, all free publishing and private-content checks. No production migration, model purchase/download or PR without its applicable authorization. Model activation and real-quality evidence are separate from fixture tests.

## Tasks

- [x] Registry: common/topicregistry and additive schema migration. Optimistic definition versions; idempotent retry; isolated PostgreSQL up/down and legacy topic/follow preservation.
- [x] Meaning core: common/topicsemantics. Article revision fingerprint, model/dimension validation, bounded Elasticsearch inference adapter, eligible-only input, margin-based abstention and controlled-vector tests.
- [x] Vector storage: common/topicvectors. Strict mapping, immutable definition/model keys, nearest query scoped to current registered definitions, exact model and topic, cosine-score conversion, finite vectors, partial-result rejection and bounded requests.
- [x] Background integration: blog-only optional reconciliation that checks the current source revision and eligibility before derived-metadata CAS; default disabled; no synchronous publishing dependency. Dry-run maintenance/rollback keeps article content intact.
- [x] Public projection: only current validated senses in metadata; missing/old metadata falls back to existing behavior. Author autocomplete keeps the full registry.
- [x] Frontend: existing topic pages accept populated explicit sense selection with matching canonical/structured-data identity, no new hardcoded topic route or Create menu entry. Preserve literal topics, category views, registered follows and symbols.
- [x] Integration: fixture-driven old/new service compatibility, auth/privacy, stale edits, classification outage/disabled mode and actual configured-model relevance benchmark when available.
- [x] Delivery: focused tests, affected full suites/build, independent review, commit/push GorillaGigabytes. Owner creates/merges PR unless explicitly asking the agent.

## Activation evidence

The previous discovery release is verified live across 19 pages and all 439 current eligible article URLs. Google inspection still shows an older crawl, and new continuation/category URLs are not yet known to Google. Production-user increments, paying customers and revenue remain unverified. Keep all of these separate from code/test completion.

## Local verification checkpoint — November 30

Registry PostgreSQL regressions passed against isolated schemas (90.5% statement coverage). Core, configuration, vector and processor tests passed, including server signatures, strict partial-response rejection, duplicate-topic abstention and missing-index write-alias requirements. The actual English model also passed through the application processor for clear AI/fashion examples, ambiguity and repeated processing; this uses an in-memory vector store, not live Elasticsearch.

The real English quantized ONNX helper has 22.44 MiB of selected model assets. Its measured peak working set was 100.9 MiB in the local probe, with one logical CPU affinity and a 256 MiB process cap. This is measured local evidence, not a production capacity guarantee. The 32-case fixture ranked all clear cases correctly but accepted only 17; it accepted three mixed-topic examples, so production-wide relevance thresholds remain unapproved.

Frontend final source passed 2,685 tests across 290 files, lint with existing warnings, and a production build. A separately configured local fixture build is being prepared for current-source HTTP and visible browser verification. One combined backend run encountered a file-change/import-graph race while service code was still being edited; the stable service package subsequently passed. The stable main build/vet is still pending and the earlier failure is retained in evidence.

Actual Elasticsearch 8.16.1 connectivity was verified through the official CLI inside the existing local network. Dedicated vector integration, final visible browser checks and delivery are still pending. At that checkpoint, no semantic change had been committed, pushed or activated in production. See the final delivery record below.

The paid organization stash includes another migration numbered 000027. Before restoring that separate feature, renumber its organization migration against the updated schema history; do not apply two migration files with the same version.

## Final code delivery — November 30

Backend implementation was committed and pushed with GorillaGigabytes; frontend implementation was also committed and pushed with GorillaGigabytes on codex/semantic-topic-discovery-20261130 in their original repositories. No pull request was created and nothing was deployed by this work.

Final stable service tests, application build and scoped vet passed. The final database suite passed, including server provenance, source freshness, unsupported-source skips and explicit completion guards. Real PostgreSQL registry tests preserved legacy topics/follows. Real English model/native processor and recorded real-ES native adapter tests passed. The optional helper's final 13 Python tests passed. Independent review's implicit-index-creation finding was reproduced and fixed, then re-reviewed without a remaining P1/P2.

The dedicated disposable Elasticsearch 8.16.1 run accepted the actual 384-dimensional HNSW mapping and pinned model, separated AI/fashion results, excluded wrong-model/foreign-topic records, preserved immutable documents on conflict and refused missing-alias writes. Cleanup checked ownership and index UUID before removing only that test index/container; the original application indices were untouched.

Frontend final source passed all 2,685 tests/290 files, lint and the production build. A separate fixture-configured production build passed all 16 current-source HTTP checks for literal/sense/category/legacy/symbol topics, invalid requests, canonical/schema identity, sitemap and private-row exclusion. These checks are server/HTML evidence, not a claim that a user clicked every button. At the previous checkpoint, inbuilt-browser interaction was unverified. That limitation was resolved through the bundled inbuilt-browser runtime; the final walkthrough below supersedes it. No external browser was substituted.

Production activation remains separate: apply the additive registry migration through the owner's deployment process, provision the reviewed write alias/mapping, configure a protected pinned model service and private signing key, choose reviewed definitions/thresholds, and then explicitly enable reconciliation. The present English model rejects overlong inputs and has known mixed-topic limitations; the synthetic benchmark is not approval to categorize the whole production catalogue automatically. Existing publishing and topic creation work with the feature disabled.

Preserved state was independently checked: both paid-organization stashes still exist, the frontend tsconfig hash is unchanged and all 18 staged mobile fixes match their recorded diff hash. Current/previous verified production-user totals and net increment remain unknown, and no new growth, paying customers or revenue was established by these tests. The December 100,000 organic-click target remains a business target, not a verified outcome or guarantee.


## Final inbuilt-browser walkthrough — November 30

The final source-bound fixture production build (wC0v9z32tWW7KdPvOibWU) passed 2,689 tests across 290 files, scoped lint, type checking and the build. All 11 recorded source hashes match. The original frontend tsconfig bytes and timestamp were not changed. The final rebuilt preview passed all 16 HTTP checks again.

Actual pointer and keyboard actions in the inbuilt browser checked AI/fashion meaning filters, All Model posts, topic discovery/alphabet filters, category navigation, guest Follow routing to login, article opening/back navigation, share-dialog open/close with the configured absolute URL, the mobile menu and theme switching. Desktop, tablet and mobile screenshots and DOM measurements showed no horizontal page overflow; meaning controls wrap on mobile. Test data was synthetic and the API rejected non-GET requests. Authenticated publication/follow writes and payment flows were not exercised by this walkthrough.

The walkthrough reproduced a real related-link defect: a C# label opened the existing C++ destination. Four regressions failed before the fix and passed afterward. Related links now reuse the existing public destination lookup, without changing author tags or public URL identities. The final rebuilt browser confirmed the corrected C++ label and destination. Frontend fix commit: 581e8aaf04dd86542506200fb17ddb9125f6a965.

Evidence is retained in the local outreach tracker under semantic-topic-discovery-20261130/buttons-final-*. The user annotation tab was left untouched, temporary viewport settings were reset, dark theme restored, and the preview tab marked as the deliverable.

Both semantic branches are pushed under GorillaGigabytes. No PR was created and no production activation occurred. Production model quality and thresholds still require review; the known mixed-topic limitation is unchanged. No production registration increment, search-click gain, paying customer or revenue was established by these local checks.
