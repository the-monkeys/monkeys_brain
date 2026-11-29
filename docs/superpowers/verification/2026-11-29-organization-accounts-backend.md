# Organization accounts backend verification

## Scope and location

Backend-only organization accounts/company-page API in the original checkout `C:/Users/Dave/the_monkeys/the_monkeys_engine`, branch `codex/organization-accounts-20261129`, based on fetched main `51a5bbc`. Owner explicitly selected backend first and required the original frontend/mobile checkout stay untouched. No PR creation or production deployment.

## Behavior covered

Explicit organization profiles reuse one group/community and personal accounts. Creation, owner membership, topics and marker persist atomically. New public directory/detail/mine endpoints preserve lifecycle and membership boundaries. Existing group management/invitations remain the foundation. No billing, company domains, new editor, press releases or hierarchy in this backend branch.

## Verified results

- Existing database/services/gateway group baseline passed before implementation.
- Watched failing regressions for inactive staff visibility, missing organization behavior, transaction rollback, combined organization/public filters, elevated invitation/member authority and elevated-token listing.
- Watched failing regressions for old public profile/directory leaks, missing moderation/age-gate envelopes and pre-authentication body reads; then fixed each and reran affected tests.
- Final complete affected run: **378 passing test cases**, **0 failed records**, **3 opt-in skips** across `./microservices/the_monkeys_groups/...` and `./microservices/the_monkeys_gateway/...`.
- The skipped PostgreSQL test was separately compiled for Linux and **passed against PostgreSQL 17** in a disposable network-less container using tmpfs, no existing data mounts and no published ports. Final rerun passed after the privacy fixes.
- Actual PostgreSQL checks included public/private/draft discovery/counts, ordinary group compatibility, self versus other-user profile listings, correct viewer fields, active/removed manager membership, permission to assign elevated roles, hiding elevated bearer tokens, ordinary-member invites, forced marker failure rolling back the whole creation, refusal to drop populated profiles and old group reads after removing an empty organization table.
- gRPC in-memory transport test proves an older service rejects CreateOrganization before any ordinary CreateGroup mutation.
- HTTP tests cover authentication, trusted creator identity, validation, pagination, no-store responses, empty arrays, safe old-service errors, masked internal failures and real organization-route moderation middleware composition.
- `go vet ./microservices/the_monkeys_groups/... ./microservices/the_monkeys_gateway/...` passed.
- `go build ./microservices/the_monkeys_gateway ./microservices/the_monkeys_groups` passed.
- `git diff --check` passed.

## Independent review

Initial review found missing organization moderation/age-policy wiring and creation-body classification. Both were reproduced with failing tests and fixed. Legacy public profile/directory bypasses were also fixed with regressions. Follow-up review found a mismatch between the group service and moderation for unlisted links/active draft staff. This was reproduced and fixed in the real moderation policy with unit and PostgreSQL tests. Final follow-up: no remaining material blockers; reviewer independently reran the focused visibility test.

## Compatibility and preservation

The original frontend's staged mobile fingerprint remains `29f6832ec7b590c89102fc0f96300f490d616efc`; its branch/staging was not switched or edited. Five pre-existing modified backend files and unrelated untracked files are excluded from staging. Recorded protected backend diff fingerprint before commit: `2c22ffbd74033590a253a652071f3af1d0c9dbc2`.

The only deliberate existing-behavior restrictions are privacy/role boundaries: public discovery cannot list drafts, other-user profiles cannot reveal private memberships or impersonate viewer standing, removed staff cannot read private/draft details from retained role strings, and moderators cannot grant or read tokens for roles they lack authority to assign. Legitimate self, owner, active member and authorized manager access remains covered.

## Production order and rollback

Apply migration 000026, deploy all groups-service replicas, then gateway, then the future frontend separately. No new secret, DNS, Razorpay or hosting setting. Keep organization data and privacy fixes during rollback; old data-format readers ignore the table, but pre-fix vulnerable binaries are not a safe privacy rollback target. The down migration refuses to discard populated organization markers.

## Limits

Redis integration and the optional NSFW browser fixture were not run in this scope; the PostgreSQL skip was covered separately as above. Frontend/browser journeys and production activation were not performed because the owner requested backend first and protected the mobile checkout. gopls semantic checking timed out after a bounded 45-second attempt; tests, compiler and vet are the fallback. No real customer payments, production writes, user-content edits, data-volume deletion or changes to existing services.

## Growth work in parallel

Three institution outreach concepts prepared using public official sources, saved in the existing tracker folder as `institution-outreach-preparation-20261129.json`. No new email, signup, community activation or payment confirmed. Production registrations/current/previous increment and product-wide revenue remain unknown; these backend tests and prospects are not business conversions.


## Final proposed-commit verification

The original checkout contains two unrelated modified generated Go files. A temporary Go compiler overlay supplied their unchanged HEAD versions without touching the originals, so the final build/test result describes the proposed feature commit rather than those unrelated drafts. No extra worktree or frontend checkout was used.

- Final exact-source run across common moderation, groups, gateway and users: **430 passing test cases**, **0 failures**, **27 opt-in skips** in the ordinary run.
- The full common moderation binary was separately run against isolated PostgreSQL: **69 passing cases, 0 failures, 0 skips**, including existing NSFW/age/reveal, privacy, scanner and new group-visibility policy coverage. Its prerequisite application migrations ran in disposable per-test schemas.
- The separate real organization database integration case also passed, including migration, transaction, manager/invitation and legacy profile/discovery compatibility checks.
- Redis integration and the optional NSFW browser fixture remain unexecuted. Database-backed opt-in cases were covered by the isolated runs above. These counts are separate runs with overlapping unit cases, not an additive total of unique tests.
- Final `go vet` and builds for groups, gateway and users passed with the same overlay.
- No remaining material review blockers.
- Disposable PostgreSQL container stopped after checking its exact task ID/label. All other running containers were unchanged; no existing data volume or application service was stopped or deleted.
- Deploy migration 000026, then users (moderation host), all groups replicas, then gateway. Frontend remains a later task. No new environment secrets, DNS or payment settings.
