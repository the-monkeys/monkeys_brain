# Publication and permission regressions — 1 December 2026

This report covers the current semantic-topic branches and restored local data.
It is not a production deployment or a claim of complete security certification.

## Reproduced defects and changes

- An initial UI Publish request returned 401 twice at 05:14:01 UTC, with a
  successful session refresh between them. Its first draft-save acknowledgement
  arrived at 05:14:28 UTC. Later publish requests succeeded. The frontend now
  captures pending editor text, waits for its final ordered save acknowledgement,
  and checks the actual Publish capability before publishing or scheduling.
- The authenticated publication-readiness endpoint returns 200 only with Publish,
  202 while a new record has only Create, and 403 for existing read-only access.
  It does not grant or bypass permissions. Older gateways retain their existing
  publish checks through the frontend's 404 compatibility path.
- A late draft replacement previously overwrote published/archived state in all
  three regression cases. Draft writes now check stored lifecycle state and use
  conditional indexing. Scheduled draft edits preserve the authoritative schedule.
- Group moderators may manage ordinary members, but cannot remove/ban active
  co-organizers, assign privileged roles, create privileged invites, or read their
  tokens without manage_roles. Former/inactive staff remain normally moderatable.

## Verification

- Full Go regression packages for blog, gateway and groups passed with Go's
  optional module index disabled for the local build environment. The final
  viewer-with-Create readiness case also passed separately.
- Rebuilt local groups/blog/gateway containers were replaced in place. Their
  exact environments, network membership, container names, mounts and host
  bindings were preserved. No persistent service or volume was recreated.
- All 13 focused live API checks passed against the rebuilt containers, including
  active co-organizer protection, privileged role/invite restrictions, normal
  member invites, and owner/guest/reader/pending publication readiness.
- Earlier functional API evidence records 72 passing lifecycle checks and the
  failing moderator-removal case now covered by the live regression above.
  A platform interruption stopped the broader permission-testing agent; staff
  timeout and unfinished storage/provider cases are not reported as passing.
- The second article, lxd9so, published on its first original UI click, with eight
  blocks and the correct owner. Both new topics were stored in PostgreSQL under
  General. The corrected frontend's final browser result is recorded in its PR.
- All 729 original article content/ownership/publication snapshots matched.
  Every original row in the seven PostgreSQL baseline tables remained present
  and unchanged; new local fixtures are additive. Protected mobile staged and
  unstaged diffs, branch head and stashes matched the original snapshot.

## Release bounds and growth

The paid-organization stashes and protected mobile work remain separate. Semantic
activation is optional and requires a verified production embedding endpoint and
reviewed registry definitions; the local model facade is not a production service.
External OAuth, payment, delivery and production infrastructure verification are
not inferred from local unit tests. See the deployment runbook.

This release does not guarantee 100,000 organic search clicks/month. Production
registered-user current/previous totals and increment remain unverified, as does
a current production monthly organic-click baseline. Local fixtures are excluded.
No new outreach was sent. The broader backlog remains incomplete; planned
features, confirmed defects and operational activation are distinct inventories.
