# Semantic topic UI completion plan

**Goal:** Make the current Topics explorer and existing topic pages expose article-context meanings, verified with the real English model, without changing author text, tags, URLs, publishing, or access rules.
**Spec:** ../specs/2026-11-30-semantic-topics-design.md and the owner's explicit request to finish the whole flow. The owner has already chosen the Elasticsearch/background-English-model approach and directed execution without further approval questions.
**Architecture:** Reuse the signed derived topic_senses backend projection and the existing optional ?sense= views. Keep literal topic pages and author registry authoritative. Search results may show populated meaning links; no model runs on a visitor request. The local model is a separate bounded CPU process and production stays unactivated.
**Working branches:** codex/semantic-topics-ui-20261130, created in each original checkout from freshly fetched main. Carry existing semantic foundation commits and preserve the current Topics design, all stashes, staged mobile work and unrelated generated-file changes. GorillaGigabytes authorship; commit/push after verification; owner creates the PR.

## Tasks and verification

- [x] Restore existing backend foundation and optional frontend sense views on the new branches; preserve current design changes.
- [x] Add failing frontend tests proving Explore search exposes separate AI/fashion meaning links for one unchanged literal model topic, supports qualified searches, hides empty/private/invalid assignments, and keeps no-metadata fallback and author autocomplete.
- [x] Add a small derived meaning-directory helper and connect it to the existing explorer search and existing topic/sense destinations. Preserve default literal lists and category alphabet behavior.
- [x] Prepare the existing real pinned English model and minimal local-only integration configuration using the ONE populated Compose project. Do not restart old smoke stacks or other products. Back up target local data/config before additive migration/projection operations.
- [x] Resolve actual topic IDs, register reviewed AI/fashion definitions additively, provision only the dedicated vector alias, enable bounded local enrichment and demonstrate current-source-signed projections on AI/fashion articles. If suitable existing examples do not share the ambiguous topic, add clearly scoped local-only demonstration articles through the existing publishing flow; never edit existing author content to manufacture a match.
- [x] Test model outage/unresolved/stale/privacy behavior, old topic and multiword topic publishing compatibility, and no inference on browser reads.
- [x] Run focused and full frontend checks, affected Go/model tests, production frontend build with isolated configuration, source-preservation checks, and visible inbuilt-browser desktop/mobile search -> meaning -> correct article -> Back flows.
- [x] Obtain independent review, correct confirmed findings, commit and push only relevant changes as GorillaGigabytes. Save production configuration instructions and exact local evidence; no PR, production deployment, or traffic/revenue claims.

## Review focus

1. Ambiguous/shared tags stay literal; a meaning must never acquire another topic's articles.
2. Absent/malformed/stale metadata, conflicting sense identities and model outages retain the legacy route and publishing path.
3. No private, moderated, draft, scheduled or archived content appears in meaning links/counts.
4. Meaning searches and alphabet selection remain consistent; author autocomplete retains empty/new multiword topics.
5. All model/registry/vector writes are separate from author content and revisions, with measured preservation and real-model evidence rather than replayed labels.

## Execution ledger

- Ruling: finish the already approved architecture directly rather than repeat design approvals; the current request explicitly asks for end-to-end execution.
- Ruling: reuse the optional sense-page implementation from the existing semantic frontend branch; its current absence from the design branch caused the UI to discard topic_senses.
- Growth baseline: production registrations/current/previous/increment remain unknown; no outreach or production traffic change is counted from local test work. Existing tracker/outreach history remains intact.


## Final local verification

See docs/verification/2026-11-30-semantic-topics-ui.md for real-model/API/browser, outage/retry, source-preservation, tests and retained failure evidence. Backend implementation 34a686c and frontend 39bd4149 were verified on the remote feature branches as GorillaGigabytes. No PR was created and production remains unactivated. The user creates the PRs and deploys.
