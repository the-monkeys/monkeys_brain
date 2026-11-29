# Organization accounts backend

This first backend release explicitly creates an organization profile backed by one existing group/community. Personal logins, content ownership and existing group APIs are preserved. It is not a verified-company badge, a paid-plan entitlement, a new company login or a hierarchy of departments. The frontend is a later release; no existing UI is changed by this branch.

## Endpoints

All paths are relative to the current gateway base.

- `POST /api/v1/organizations`: authenticated; accepts the existing group creation body with `name`, explicit `visibility` (`public`, `private`, `unlisted`) and optional description, logo/cover, topics and location. Returns HTTP 201 with `{ "message": "organization created as draft", "organization": <group> }`. Creator identity comes from authentication, never a supplied account ID.
- `GET /api/v1/organizations`: public, published organization profiles only, with `limit`, `offset`, `q`, `country`, `region`, `city` and `topics` filters. Returns `{ "organizations": [], "total": 0 }` when empty. A `status` query cannot expose drafts.
- `GET /api/v1/organizations/mine`: authenticated caller's active organization memberships, including permitted private/draft memberships. Caller identity cannot be replaced with a username or query account ID.
- `GET /api/v1/organizations/:slug`: existing group visibility rules, with inactive staff denied private/draft access. Ordinary groups without an explicit organization profile return 404. Unlisted published profiles retain existing link-access behavior; private profiles remain member-only.

Responses retain existing snake_case group fields, immutable group slug and organizer account identity. New reads use `Cache-Control: private, no-store` and vary on authorization/cookies. Organization response envelopes use the backing group's moderation and age/reveal policy; a new route is not an exemption. Creation bodies are not read by global request middleware before authentication, with or without an idempotency key. Clients should handle an unavailable organization service without substituting ordinary group creation.

## Reused management

Use the returned group's slug with the existing group endpoints for settings, publish, deletion, logo/cover uploads, rules, members, role changes, invite links, articles, discussions and events. Those APIs and their authorization remain the backing permission boundary. This release does not publish a draft automatically or create an organization-wide author identity. Existing published articles are not moved or rewritten.

Elevated member additions and invitations require `manage_roles` as well as membership-management authority. Moderators may still invite ordinary members; they cannot list bearer tokens that would grant elevated roles. Owners and authorized managers retain their role-management capabilities. Removed managers do not retain private/draft detail access merely because a historical role value remains. Public group discovery cannot request drafts, and anonymous/other-user profile listings include only published public groups without falsely assigning the target member's role to the viewer. Authenticated self listings retain private memberships.

## Deployment order

1. Apply migration `000026_organization_profiles.up.sql` through the existing migration process.
2. Deploy the users service, which hosts the moderation RPC and the compatible group visibility policy.
3. Deploy all groups-service replicas, which implement the four additive organization RPCs.
4. Deploy the gateway, which exposes the organization endpoints.
5. Add the organization frontend separately after its original checkout can be updated safely.

No new environment secret, payment setup, DNS record, domain alias or hosting service is required. Existing group/user/article tables are not reclassified or backfilled. Creating an organization profile and its backing group, organizer membership and topics is atomic.

An older groups service rejects the new RPC before creating anything; the new gateway maps this to HTTP 503. Existing routes continue using their existing RPCs. Do not deliberately leave the new groups service without its migration: organization creation must roll back on marker-write failure.

## Rollback

Retain the additive organization table and records when disabling the feature or rolling back the gateway. Older group code can read the backing data format, but binaries without the privacy fixes in this branch are not a safe rollback target: they can expose private/draft group metadata through legacy discovery paths. Keep those fixes deployed or backport them into a rollback build; deploy every groups-service replica before enabling organization creation. The down migration refuses to drop the table while profiles exist, to avoid losing organization identity. Deleting a backing group through its existing authorized lifecycle removes only its associated marker through the foreign key. Existing paid-event deletion protection remains in force.

## Local verification

`go test ./microservices/the_monkeys_groups/... ./microservices/the_monkeys_gateway/... -count=1`

`go vet ./microservices/the_monkeys_groups/... ./microservices/the_monkeys_gateway/internal/groups/...`

`go build ./microservices/the_monkeys_gateway ./microservices/the_monkeys_groups ./microservices/the_monkeys_users`

The opt-in `TestOrganizationPostgresIntegration` requires `MONKEYS_ORG_TEST_POSTGRES_DSN` pointing at the dedicated loopback `organization_test` database. It creates a uniquely named temporary test schema and must be used only with an isolated disposable database. It covers actual migration/rollback, organization/public-count isolation, normal-group compatibility, active/removed memberships, elevated invite authority, token visibility and rollback of a forced marker failure. No production database is part of the test.

Full production activation, frontend/browser journeys and production growth are not established by these backend checks. See the dated verification record for exact outcomes and skipped checks.


The shared moderation policy retains unlisted link access and active managers' draft access to match the group service, while still denying ordinary draft viewers and inactive staff. This policy lives in the existing users service; no new moderation service is introduced. Its full PostgreSQL-backed regression suite is part of the final verification.
