# User journeys and permissions verification plan

> Execute the owner's existing request on the current semantic-topic branches. Parent owns browser verification and integration; independent API and deployment investigations use disjoint files. Codex raises paired PRs; the owner merges and deploys.

**Goal:** Finish local user-journey and direct API permission verification, fix reproduced failures, preserve original data and mobile staging, commit/push verified changes, raise paired PRs, and document model deployment.

**Architecture:** Test the actual restored local services and built frontend. Use new fictional accounts/content for mutations, retain original-record fingerprints, and exercise permissions through normal routes. PostgreSQL taxonomy ownership and Elasticsearch derived projections must be established from source before writing deployment instructions.

**Tech stack:** Go, PostgreSQL, Elasticsearch, Next.js, Vitest, local HTTP and inbuilt browser.

## Constraints
- Keep both current codex/semantic-topics-ui-20261130 branches; preserve all stashes and unrelated files.
- Do not modify local/the_monkeys, its index, original user content, production, other products or external email/payment destinations.
- Synthetic local records are excluded from growth metrics. No permanent deletion of original records.
- Record exact observed outcomes and untested provider dependencies. Passing unit tests do not substitute for browser/API journeys.

## Tasks
- [ ] Save source/index/stash hashes and compare original article/topic fingerprints before local mutations; inspect existing runtime and safe local test accounts/mail interception.
- [ ] Execute guest and authenticated browser journeys: registration/OTP/login/logout/reset, profile, draft/save/edit/publish/republish/withdraw, groups/membership/discussions, events/RSVP/manage/cohosts/calendar, notification and Studio controls, topic meanings and error recovery. Check desktop, tablet and mobile.
- [ ] Execute direct API matrix using actual roles: guest, owners/nonowners, members/nonmembers/inactive members, group staff, event hosts/cohosts, platform staff; validate private reads, unauthorized writes and invalid/expired credentials.
- [ ] For every reproduced defect add a failing regression, implement a focused fix, rerun the original API/browser case and affected tests.
- [ ] Run full frontend regression/type/lint/build and relevant backend regression/integration checks; review changes and repeat affected live journeys against final source.
- [ ] Verify model/registry/vector architecture and write exact deployment, activation, preservation and rollback instructions with safe operator checks.
- [ ] Recompare original data/mobile/stashes, save complete safe evidence matrix, commit relevant changes and push as GorillaGigabytes. Report both engineering and unchanged/unverified growth records.

## Review focus
Cross-owner updates; removed/inactive membership; private-content cache isolation after logout; unchanged published revisions and topic ownership; backward-compatible model-disabled/outage behavior; incomplete external-provider tests must remain explicit.
