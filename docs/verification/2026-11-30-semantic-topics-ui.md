# Semantic Topics: local end-to-end verification, 30 November 2026

Branches in both original checkouts: `codex/semantic-topics-ui-20261130`.
Base main: backend `51a5bbc`, frontend `53edab64`. Existing semantic backend and
optional sense views were carried forward; the Topics design and unrelated
mobile work were preserved. No production deployment or PR is part of this work.

## Verified behavior

- Normal authenticated draft WebSocket saves and publishing created fictional
  local examples carrying the same `model` and `model notes` tags. New multiword
  topics were created by the existing asynchronous path under General.
- Reviewed definitions were attached to the actual newly created topic ID, not
  replacement legacy topics. The real pinned English MiniLM encoder produced
  384-dimensional definition vectors in a dedicated Elasticsearch write alias.
- The background worker assigned `ai-model` to `mrai01`, `fashion-model` to
  `mrfa01`, and no meaning to the ambiguous `mrno01`. These were not replayed
  classifications. Public metadata returned the matching meaning allowlist.
- In the inbuilt browser, search `model` exposed both populated meanings.
  Each meaning showed only its matching example and opened the full article.
  The literal topic retained AI, fashion and unresolved articles. Switching
  alphabet filters and then searching did not hide matching meanings.
- With only the private model bridge returning 503, normal publication of one
  further owned fixture returned 200, anonymous reading worked, and no meaning
  was fabricated. Existing fashion results and full article reading worked.
  After restoration, the normal worker retry assigned AI; that extra fixture
  was returned to draft. The three intended reader examples remain public.
- Phone (390), tablet (768) and desktop (1440) layouts were rendered in real
  browser frames using the same built app and actual local API. Document widths
  were 376, 754 and 1426 respectively: no horizontal page overflow. Search entry
  worked in the frames. Meaning-button navigation was checked on the normal
  desktop tab; the browser tool could not focus/click nested-frame links.
  Temporary review routes were removed afterward.

## Corrections and retained failed evidence

The real run exposed the protobuf omitted-false moderation response mismatch.
The compatibility fix accepts only the observed safe gateway Access shape with
an explicit root false, matching identity and positive revision. Regression
checks retain fail-closed behavior for malformed, unavailable, private and unsafe
responses. Independent review found no remaining P1/P2 blocker in this fix.

The editor also requested a WebSocket-token endpoint absent from the existing
backend. A narrow same-host 404 cookie-auth fallback preserves token deployments,
401/403 failures and the existing publishing/autosave/scheduling behavior.

Review found long meaning labels could overflow mobile buttons; bounded wrapping
and automatic height now preserve the label without overflow.

Initial local fixture IDs contained hyphens incompatible with the reader's
existing URL convention. Those three owned examples were returned to draft and
recreated with normal IDs. Their failed reader evidence remains in the local
verification directory; no URL/parser change was made to hide the fixture error.

The first isolated frontend build attempts had test-configuration import alias
errors. They are retained; the final build passed using an isolated configuration
with the same source alias as the real app. The original tsconfig hash remained
`47e6e391e8375343b88ca0c6730e35f17691f034f710c72e40759d2e8ab72c0c`.

## Checks

- Complete frontend suite: **291 files, 2,721 tests passed**.
- Final affected Topics/editor rerun after review: **4 files, 99 tests passed**.
- Frontend production build and type checks passed. Full lint exited 0 with
  existing project warnings; no dependency updates or warning-suppression edits.
- Backend checks passed: `common/topicsemantics`, `common/topicregistry`,
  `common/topicvectors`, `config`, blog `internal/topicenrichment`,
  `internal/database`, and `cmd/topic-senses`, including the real English provider.
- Independent source review completed; confirmed responsive finding corrected.
- Compared all **729 original article records** for body, tags, title, summary,
  ownership, publication time and canonical slug: **zero changes**.
- Compared all **2,472 original topic rows** including identity/category/owner:
  **zero changes**. Protected staged mobile diff hash remained
  `29f6832ec7b590c89102fc0f96300f490d616efc`.

The populated local Compose project remains the only running Monkeys stack.
Other products were left running. The built local frontend remains on port 3099.
Backups, private credentials and signing keys remain outside Git.

## Production and business status

Follow `docs/topic-semantics-operations.md`: additive migration, protected pinned
model, reviewed definitions, dedicated index, private signing key and explicit
worker settings are required before production activation. Existing releases
without semantic settings remain disabled and literal topic views still work.
Only topics with reviewed definitions receive meanings; mixed-input model quality
remains limited and the local thresholds do not establish production precision.

Production users, net registrations, search-click gains, paid customers and
revenue remain unverified. Local demo accounts, article views and test traffic
are excluded. Existing outreach history and recipient restrictions were retained.
