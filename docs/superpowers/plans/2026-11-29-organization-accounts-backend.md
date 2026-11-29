# Organization accounts backend implementation plan

> **For agentic workers:** Execute this approved backend-only scope with the executing-plans workflow; use the specification and record test evidence before committing.

**Goal:** Add explicit organization creation and organization-only discovery while reusing existing group ownership and membership.

**Architecture:** A marker row attached to a group; additive RPCs and REST endpoints in existing services. No new service and no changes to personal accounts or frontend.

**Tech Stack:** Go, Gin, gRPC/protobuf, PostgreSQL, sqlmock and httptest.

**Spec:** docs/superpowers/specs/2026-11-29-organization-accounts-backend.md

## Global constraints

Original backend checkout only; frontend/mobile remains untouched. Latest main base 51a5bbc. GorillaGigabytes for author, committer and HTTPS push. Preserve the five pre-existing modified backend files and all unrelated/untracked work. User creates/merges PR and deploys. No private content or existing free rights change.

## Review focus

- New gateway with old groups service must not silently create an ordinary group.
- Public query status must not reveal private or draft organization metadata/counts.
- Removed staff must not regain private/draft visibility from a retained role value.
- Ordinary group creation must not write an organization marker; failed marker write must roll back the whole creation.
- Mine must use the authenticated immutable identity and remain separate from public profile lookup.

## Tasks

- [x] 1. Record red tests for the retained-role privacy case; add additive protobuf RPCs and regenerate only gateway_group generated files using installed grpc_tools and Go plugins. Extend the GroupDB contract with the four organization methods. Preserve all existing wire field numbers.
- [x] 2. Write failing database tests for transaction/rollback and list/detail scope. Add migration 000026. Extract shared create/list helpers without changing old public method signatures; add organization marker behavior. Confirm marker absence on old CreateGroup. Test mandatory public/published filters and self-only membership lists.
- [x] 3. Write service and REST tests before adding methods/handlers. Add the organization methods in the groups service, enforce visibility and authenticated mine access, add the dedicated gateway routes with existing rate limits/auth/idempotency, and return a clear unavailable result for an old service. Use existing group routes for lifecycle and manager/invite actions.
- [x] 4. Run affected unit/regression tests, vet/build and local transport/migration checks as available. Review the complete diff, fix material findings with regression tests, and document production ordering plus future frontend API examples. Verify original unrelated diff and frontend staged hash are unchanged. Commit only feature files and push the codex branch as GorillaGigabytes; do not create PR or deploy.

## Work ledger

Baseline: original backend latest main fetched; feature branch codex/organization-accounts-20261129 created. Existing database/service/gateway group tests pass. Frontend audit read-only; owner instructed backend first.

Ruling: classification is an explicit organization profile, not a verified-company status; no approval authority was specified, so do not invent one. Cost if wrong: later verification can add a separate state without changing ownership.

Ruling: one backing community in the first version; defer organization/subgroup hierarchy to preserve existing permission boundaries. Cost if wrong: future parent links require separate design.


Verification checkpoint: 372 passing cases in the full affected gateway/groups run, no failed records; 3 opt-in tests skipped (PostgreSQL, Redis and browser fixture). The PostgreSQL case was then compiled for Linux and passed against a disposable network-less PostgreSQL 17 container using tmpfs, with no existing application mounts. go vet and both service builds pass. gopls timed out after a bounded 45-second attempt; compiler, tests and vet are the semantic-verification fallback. Whole-change independent review remains pending before commit.

Ruling: new invitation regressions exposed missing role authority in the reused flow. Require manage_roles to add elevated members or create elevated invites; hide elevated bearer tokens from callers without that authority. Existing organizer/co-organizer role management and ordinary-member invites remain supported. This is a privacy prerequisite of reusing invitations for organizations, not a new subscription or permissions redesign.

Protected frontend staged diff remains 29f6832ec7b590c89102fc0f96300f490d616efc. Pre-existing backend diff fingerprint recorded before commit is 2c22ffbd74033590a253a652071f3af1d0c9dbc2; exclude those files from staging and verify again afterward.


Review follow-up: reproduced and fixed missing organization route/envelope moderation, creation body reading before auth, and legacy group directory/profile leaks. Organization DTOs map to existing group moderation identities and preserve reveal/age policy; all recognized creation bodies remain unread by global middleware before auth. Public directories enforce published scope, other-user profiles expose public published membership only, and caller-scoped viewer fields are retained only for self. Full regressions and PostgreSQL integration rerun after these changes. Safe operational rollback must retain/backport these privacy fixes even though the added table is data-format compatible with old readers.


Final readiness: no material reviewer blockers. Real policy mismatch fixed; 430-case exact proposed-source suite passed, full PostgreSQL moderation run passed 69 cases, organization PostgreSQL integration passed, and users/groups/gateway vet/build passed. Commit and push are the final delivery actions recorded in Git/GitHub; no PR or production deployment is part of this task.
