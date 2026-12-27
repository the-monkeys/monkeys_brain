# Orbiter on Monkeys

Orbiter owns collection, permissions, article storage and approved briefs. When configured, the Monkeys Gateway starts one shared read at startup and refreshes on demand. Each process keeps a bounded, in-memory snapshot. The web app reads through the Gateway. Blog and the Monkeys database have no Orbiter integration.

## Deployment

1. Deploy Orbiter first. Follow its public reader runbook for source approvals, tenant grants and a private network. Verify a new scheduled capture appears in the reader. Keep all reader credentials on Orbiter. A new installation initially returns approved headlines only.
2. Set `ORBITER_HEADLINES_URL` on the Gateway to the private reader's `/v1/headlines` endpoint. Use private HTTPS across hosts. Keep credentials out of the URL. An unset URL disables the feed.
3. Set `ORBITER_SEO_START_AT` on the Gateway once to the actual launch instant in RFC 3339 format with a timezone. Preserve it across releases. Missing or invalid settings leave individual stories out of search.
4. Before routing traffic, request `GET /v1/headlines` privately and then `GET /api/v2/orbiter/headlines?limit=1` through each new Gateway instance. Check for HTTP 200 and a JSON `headlines` array. Allow 12 seconds per request. Retry transient failures serially after 5, 10 and 20 seconds. Stop on access denial. Run this once during rollout, since each direct reader request scans the archive.
5. Deploy the web app with its normal Monkeys API URL. Verify the same new story appears once in `/api/v2/orbiter/headlines`, opens on Monkeys as a guest and as a member, and credits the publisher and source publication time. Verify withdrawals disappear after refresh and headline-only pages stay out of the sitemap.

No Monkeys migration is required. If an earlier development preview applied migration 27, keep that database separate from the normal migration runner until its version is reconciled. Do not drop tables or force a schema version on a shared database.

To disable news, unset `ORBITER_HEADLINES_URL`, recreate the Gateway instances and confirm an empty feed. Preserve the launch timestamp. Shutting off the reader alone leaves the outage cache available.

## Public news and on-site reading

`GET /api/v2/orbiter/headlines` returns `{"headlines":[]}` when disabled. Nonempty results include `has_briefs` for all matching stories before pagination, so the newsroom can determine its search eligibility in one request. The upstream reader supplies `headlines` in descending publication order with `source_url` as the stable tie breaker. Each row requires `headline`, `source_name`, a direct HTTPS `source_url` without credentials, query or fragment, and RFC 3339 `source_published_at`.

Pass `?limit=12` for the first twelve rows and optionally `q` to filter by publisher or title before limiting. The response includes the matching `total` for nonempty results and a `publishers` count by source before applying the optional exact `publisher` filter. An open visible page revalidates every five seconds using HTTP validators. Expanding requests 24 more entries and replaces the visible window as a unit so that new arrivals, edits and removals cannot produce overlapping pages. Incomplete or oversized upstream responses (over 8 MiB) never replace a valid snapshot.

Concurrent requests share one refresh. A cold request with no verified snapshot waits for the reader. During active browsing refresh runs in the background. After an idle period the gateway waits up to 250 ms for changes before using the last verified snapshot while the scan finishes. Following a successful scan the gateway waits four times the scan duration, bounded between four and fifteen seconds, before refreshing on demand. The local reader allows eight seconds for the database and the gateway allows nine for the reader. A cold outage returns 503 with `Retry-After`.

Eligible stories remain readable regardless of publication date. Empty results and loss of access clear the snapshot. A temporary outage can delay withdrawals. In that case the gateway can serve the last successful snapshot for up to seven days since **verification**. A longer outage returns 503 until access is verified again. This does not delete any records.

## Story contract

The Gateway derives `story_id` from the first 12 bytes of SHA-256 of the exact source URL, encoded as lowercase hexadecimal. The list includes an introductory paragraph only for eligible original briefs. Use `category` for section filtering and `index=1` to list all substantive briefs, including archived ones. `GET /api/v2/orbiter/stories/{story_id}` returns `story` and up to four current `related` cards from the same section. It returns 404 for missing or withdrawn items. It never fetches a submitted URL.

Both `editorial_brief` and `automated_brief` need an explicit substantive flag, a valid timestamp and at least two nonempty original paragraphs. The reader supplies the publication or generation time in `reviewed_at`. For automatic briefs the gateway returns this as `generated_at` only, and the UI labels the brief as automated. The source byline and publication date credit the original reporting. Rejected or incomplete briefs remain headline-only.

Only stories marked `seo_eligible: true` receive NewsArticle markup and a story sitemap entry. Both `source_published_at` and the earliest recorded `first_seen_at` for that source URL must be at or after the fixed launch instant. An old article imported later, a new revision, a newly written brief or missing history cannot qualify an older story. Keep capture history internal. An older reader without first-seen data still works for reading. Older stories and wire pages remain on Monkeys with `noindex, follow`. Existing Monkeys blog URLs and the newsroom hub have separate indexing rules.
