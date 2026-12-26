# Orbiter on Monkeys

The public news feed and the editor inbox are independent. The Gateway can read cleared news without a tenant. Leaving the tenant unset disables the Blog sync worker, inbox and editorial selections. No publisher, extension or webhook is needed to serve headlines.

## Configuration

For the editor inbox, apply migration 27 in the existing application database before activation. Use the existing primary database configuration and the same PostgreSQL SSL mode as the public catalog.

| Server process | Environment | Value |
| --- | --- | --- |
| Blog and Gateway | `ORBITER_TENANT_ID` | Stable, unique namespace for this Orbiter client and workspace. Use a fresh namespace if the client or workspace changes. |
| Blog, Gateway and Next.js server | `ORBITER_EDITOR_ACCOUNT_ID` | One authorized Monkeys account ID. The gateway enforces the identity from its authenticated session. |
| Blog only | `ORBITER_URL` | Orbiter origin without a path. Use HTTPS on a private network. Plain HTTP is limited to loopback on the same host or network namespace. |
| Blog only | `ORBITER_API_KEY` | Private tenant key injected by the service secret manager. Keep it out of shared env files, public variables and browser code. |
| Gateway only | `ORBITER_HEADLINES_URL` | Optional server-side URL for an explicitly cleared public feed. Leave unset for the original briefs-only experience. Use a trusted internal service or HTTPS. Never point this to the private content API. |
| Gateway only | `ORBITER_SEO_START_AT` | Fixed RFC 3339 instant of the first public launch, including time zone. Preserve across restarts and upgrades. A missing or invalid value leaves all syndicated story pages readable with noindex. |

## Public feed rollout

For a new server, keep the editor variables unset. Use Orbiter's public-only reader with `READER_MODE=public-only`, `READER_COMPOSE_IP` bound to its private IPv4 address and `READER_DSN` injected for the dedicated `monkeys_orbiter_public_reader` login. The only application data it can read should be the approved `monkeys_reader.public_stories_v2` view. Do not copy the rehearsal roles, approvals or credentials.

Point `ORBITER_HEADLINES_URL` at the internal reader's `/v1/headlines` path on port 18090 within the isolated network, or use a private HTTPS endpoint across hosts. Build the frontend with its usual public Monkeys `NEXT_PUBLIC_API_URL_V2`. The browser uses the same-origin Monkeys API. Keep all Orbiter settings server-side. Use the target's regular ingestion process. The isolated RSS collector is for local rehearsal only.

1. Confirm that the Orbiter collector is working from a new capture. Compare first capture time with source publication time. A healthy reader can serve old data while collection is stopped. Use one owner per schedule. Leave the existing X publisher settings alone.
2. On the private network give the Gateway access only to the reader's `GET /v1/headlines` endpoint. Keep the reader's database credentials on the Orbiter side. Never publish its ports to the host or put the reader address in browser configuration. If the editor is enabled, keep its authenticated listener separate. A request to `/v1/articles` on the headlines listener should return 404.
3. Set the Gateway URL and the actual launch instant above. Do not reuse a rehearsal date. Check that a newly captured story appears once in `/api/v2/orbiter/headlines`, opens on Monkeys for members and guests, and shows the publisher and source timestamp. Guests must not be able to read `/api/v2/orbiter/inbox`.
4. Check a headline without an accepted brief for `noindex` and absence from the sitemap. The initial headlines-only projection produces no indexable stories. When the target supplies an eligible brief, check its canonical URL, article markup and sitemap entry.

To disable syndicated news, unset `ORBITER_HEADLINES_URL` and recreate the Gateway instances with the updated environment. Preserve the launch timestamp and verify the public feed is empty. This does not disable an existing editor or change tweet posting.

## Public news and on-site reading

The Gateway reads a public archive on demand and shares one snapshot across visitors per process. `GET /api/v2/orbiter/headlines` returns `{"headlines":[]}` when disabled. The upstream reader supplies `headlines` in descending publication order with `source_url` as the stable tie breaker. Each row requires `headline`, `source_name`, a direct HTTPS `source_url` without credentials, query or fragment, and RFC 3339 `source_published_at`. Never point the Gateway at the private inbox.

The local reader selects those fields plus `category`, `source_author`, `paragraphs`, `is_substantive`, `review_status`, `reviewed_at`, `image_url`, `image_credit` and `first_seen_at` from Orbiter's `monkeys_reader.public_stories_v2` view. The old `cleared_headlines` projection remains available. Orbiter checks the current revision automatically on every read. An enabled, approved public source, eligible article path and valid source timestamp are required. Restricted, rejected, withdrawn, blocked and summary-only items stay out. A matching reviewed title takes precedence. Source onboarding still requires approval. The external view and reader configuration must be present wherever this feature is enabled.

Pass `?limit=12` for the first twelve rows and optionally `q` to filter by publisher or title before limiting. The response includes the matching `total` for nonempty results and a `publishers` count by source before applying the optional exact `publisher` filter. An open visible page revalidates every five seconds using HTTP validators. Expanding requests 24 more entries and replaces the visible window as a unit so that new arrivals, edits and removals cannot produce overlapping pages. Incomplete or oversized upstream responses (over 8 MiB) never replace a valid snapshot.

Concurrent requests share one refresh. A cold request with no verified snapshot waits for the reader. During active browsing refresh runs in the background. After an idle period the gateway waits up to 250 ms for changes before using the last verified snapshot while the scan finishes. Following a successful scan the gateway waits four times the scan duration, bounded between four and fifteen seconds, before refreshing on demand. The local reader allows eight seconds for the database and the gateway allows nine for the reader. A cold outage returns 503 with `Retry-After`.

Eligible stories remain readable regardless of publication date. Empty results and loss of access clear the snapshot. A temporary outage can delay withdrawals. In that case the gateway can serve the last successful snapshot for up to seven days since **verification**. A longer outage returns 503 until access is verified again. This does not delete any records.

## Story contract

The Gateway derives `story_id` from the first 12 bytes of SHA-256 of the exact source URL, encoded as lowercase hexadecimal. The list includes an introductory paragraph only for eligible original briefs. Use `category` for section filtering and `index=1` to list all substantive briefs, including archived ones. `GET /api/v2/orbiter/stories/{story_id}` returns `story` and up to four current `related` cards from the same section. It returns 404 for missing or withdrawn items. It never fetches a submitted URL.

Deploy the public projection and compatible reader before the gateway, then the UI. The rehearsal uses an existing local adapter outside the versioned gateway. Its read-only public query is

```sql
SELECT headline, source_name, source_url, source_published_at, category,
       source_author, paragraphs, is_substantive, review_status, reviewed_at,
       image_url, image_credit, first_seen_at
FROM monkeys_reader.public_stories_v2
ORDER BY source_published_at DESC, source_url ASC
```

Both `editorial_brief` and `automated_brief` need an explicit substantive flag, a valid timestamp and at least two nonempty original paragraphs. The reader supplies the publication or generation time in `reviewed_at`. For automatic briefs the gateway returns this as `generated_at` only, and the UI labels the brief as automated. The source byline and publication date credit the original reporting. Rejected or incomplete briefs remain headline-only.

Only stories marked `seo_eligible: true` receive NewsArticle markup and a story sitemap entry. Both `source_published_at` and the earliest recorded `first_seen_at` for that source URL must be at or after the fixed launch instant. An old article imported later, a new revision, a newly written brief or missing history cannot qualify an older story. Keep capture history internal. An older reader without first-seen data still works for reading. Older stories and wire pages remain on Monkeys with `noindex, follow`. Existing Monkeys blog URLs and the newsroom hub have separate indexing rules.

Use an Orbiter version supporting visible-only reads and the tenant visibility stream. A missing endpoint prevents sync. Check that Blog can reach the correct host from its own network namespace.

## Editorial workflow

1. Open /orbiter/inbox as the editor. This reads private reference metadata only. Summary-only sources cannot be linked.
2. Check the source, attribution and reuse permissions. Write and publish an original article with citations and permitted media through the existing Monkeys editor.
3. Link the published article ID in the inbox. A link only selects the editor's own public article for /orbiter. Removing the link has no effect on its original publication. Use normal editorial takedown controls if an original article itself requires withdrawal.

The public feed uses the anonymous catalog and its moderation checks. Each story keeps its existing canonical URL and sitemap entry. The Orbiter collection is indexable only with eligible stories. No captured text or private source URL is served from this feed.

For a linked brief, put the credit in its own final plain-text paragraph, for example `Source: Example Press · By Jo Lin, 20 November 2026. https://example.org/story`. Omit ` · By Jo Lin` if the publisher gives no personal byline. The reader moves this citation to the header only if the URL matches the selected reference. It uses the original publication date from Orbiter. The Monkeys author and publication date remain separate. Without a matching credit, the reader shows the source domain and leaves the article text intact.

## Recovery

Blog saves the two opaque cursors and private rows in one transaction. It polls every five seconds while idle, drains a backlog in bounded pages and backs off on failure. A visible-only scan covers initial data and missed grants every 30 minutes.

During an Orbiter outage the public feed keeps showing previously approved Monkeys stories. Monkeys still checks publication, audience and moderation on every read. After five minutes without a successful check, the private inbox hides sources and blocks new selections. Upstream withdrawals and revisions take effect when sync processes them. A withdrawn or superseded record loses its selection. Restoration requires a fresh review.

To test the database path, set `ORBITER_TEST_DATABASE_URL` to a disposable PostgreSQL database and run `go test ./microservices/the_monkeys_blog/internal/orbiter ./microservices/the_monkeys_gateway/internal/blog`. The isolated live grant test requires a disposable tenant. Never point tests at production.
