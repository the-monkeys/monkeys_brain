# Organization accounts backend design

## Approved scope

Build the backend portion of organization accounts/company pages first, in the original backend checkout. The owner explicitly chose backend first and asked that the original frontend/mobile checkout remain untouched. User approval covers implementation, local verification and a GorillaGigabytes commit/push; the owner creates/merges PRs and deploys production.

## Model and boundaries

An organization is an explicitly created profile backed by one existing group/community. Add an `organizations` marker table keyed by `groups.id`; reuse the group's name, description, logo, cover, immutable slug, owner, managers, invitations, lifecycle, member permissions and content links. No user account is converted, no old group is automatically classified, and no content ownership is transferred. The classification is self-described and must not imply company verification, a paid plan or institutional approval.

This first version is one organization community, not a hierarchy of departments/groups. It confers no access to another existing group. A future hierarchy must preserve independent subgroup permissions. Existing group APIs can edit details, publish, manage invites/members, upload images and handle content, using the returned group slug. No duplicate permission or login system.

## New API contract

Add dedicated GroupService RPCs using existing request/response messages: CreateOrganization(CreateGroupReq)->GroupResp, GetOrganization(GetGroupReq)->GroupResp, ListOrganizations(ListGroupsReq)->ListGroupsResp, GetUserOrganizations(ListGroupsReq)->ListGroupsResp. New method names ensure an older groups service rejects the new operation before creating an ordinary group. REST exposes POST /api/v1/organizations, GET /api/v1/organizations, GET /api/v1/organizations/mine and GET /api/v1/organizations/:slug. Response keys are organization or organizations plus total; preserve snake_case group JSON fields and the existing creator-as-organizer contract. Writes require authentication and use the existing creation-idempotency guard.

POST accepts the current GroupBody and creates a draft group, active organizer membership, topics and organization marker in one transaction. Existing ordinary group creation performs exactly the old steps without a marker. No ordinary-group conversion endpoint is added. Existing group routes remain available to manage the organization community.

Public directory returns only marked public published groups; caller-supplied status cannot expose drafts. Mine requires the signed-in immutable account ID, lists only that account's active marked memberships, and rejects another username. Detail checks existing visibility and active standing; absent marker, drafts/private records without permission and ordinary groups return not found. Do not leak restricted metadata through public discovery or counts. Do not let removed staff retain visibility because a historical role string remains.

## Compatibility and production

Migration 000026 adds the independent table, with primary/foreign key and delete cascade for its marker only. Existing groups, members, users, article rows and APIs retain their schema/meaning. Apply migration before deploying the users service (moderation policy), all groups-service replicas, then gateway, then the future frontend. Older binaries ignore the added table. For rollback, retain the table and the privacy fixes; older data readers ignore the table but older vulnerable binaries are not a safe privacy rollback target. The destructive down migration must refuse to discard existing organization markers. No new environment secret, DNS setting or payment configuration is needed. An unsupported old service yields a clear service-unavailable response for new organization operations; old routes continue working.

## Exclusions

No frontend edits, subdomains, company-login integration, billing, research editor, press-release workflow, verified badge, conversion of existing groups, new company actor for articles, hierarchy, live emails or production deployment. Existing free access, NSFW/age rules and content ownership remain unchanged.

## Verification

Use transaction/SQL tests for marker creation and rollback, normal-group compatibility, filtered paginated discovery/counts, caller-scoped membership and not-found behavior. Service tests cover public/private/draft, removed staff, unrelated viewers, missing auth and nil/error results. REST tests cover creator identity, invalid payload, no cache sharing, pagination, old-service rejection, routing and authentication. Check generated RPC transport with bufconn where useful. Add a focused privacy regression for inactive staff role strings in the shared group visibility predicate. Run existing affected tests and build gateway/groups. Exercise migration in a disposable local database if available; never use existing production/local application data for a test. Record any unavailable integration check.


## Review clarifications

Organization envelopes and routes must participate in the same moderation and age/reveal checks as their backing groups. Add organization creation to the global creation classification and leave request bodies unread until authentication. Legacy public group directory/profile paths must not bypass private/draft organization visibility. Preserve self access and never stamp another person's role onto the viewer response.
