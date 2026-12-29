# Article analytics

Apply the web and backend changes together. No migration, new service or required environment variable. Keep existing broker credentials and a consistent Gateway JWT signing secret across replicas.

## Release and verification

1. Release the web client first. On a legacy Gateway it has no receipt and sends no new event. The legacy Blog continues counting lookups until upgraded.
2. Release Activity, Blog and Authz, then Gateway. Drain old Blog instances before enabling the new Gateway. Keep the rollout short. Old clients on the new backend can read normally but contribute no verified opens. Mark this change of definition on reports. A rollback to the old Blog revives the lookup bug.
3. Compare the article stats read_count before and after several stats calls, server rendering, one visible article open and a reload in the same half-hour. Expect changes of 0, 0, 1 and 0 once Elasticsearch refreshes. Leave the page after 10 seconds to check valid_views. Check the Activity consumer, queue depth and both homepage sorts after restart.
4. Retain historical indices. Do not subtract old Localhost or Columbus rows by guesswork. For production backup transfer use incremental Elasticsearch snapshots or a supported repository replica with a consistent copy. Never sync live node data directories between NUCs.

## Interpretation

A recent access-checked detail response issues a short-lived receipt. The page reports an open after 1.5 visible seconds. Duration is capped at 30 minutes and retains the largest cumulative visible interval reported for that article and reader within a fixed UTC half-hour. This handles retries and overlapping tabs conservatively. Separate visits in the same window can understate time. Delivery is best effort, including unload and network failures.

User identifiers for unique-reader estimates rotate monthly. Signed-in activity still carries the existing account relationship. Estimates spanning months may count a reader more than once. Guest identity can be reset. These events are unsuitable as independent proof of a person or a prize claim. Keep giveaway eligibility and final claims in a separate transactional ledger if that feature proceeds.

The regular activity index rotates monthly in UTC. Existing daily indices and new months are searchable through the same wildcard. Replays across UTC midnight target the original month. Historical analytics and Trending queries retain their current eligibility criteria. Check external index templates and retention jobs that assume daily index names before rollout.

## Optional diagnostics

The staff desk also offers a separate, optional full-IP choice under /cookies. It starts off for everyone, including users who enabled aggregate diagnostics. Both choices must be on for the browser to send `read_details` on a verified open. No full address from this path enters the broker, the public stats API or the Elasticsearch article index. The Gateway writes to the existing private Redis cache with a 24-hour TTL, keyed by the opaque half-hour read session. Replays cannot prolong a live entry. Restrict cache access and account for persistence and backups separately. Disabling the choice applies to future opens.

The observed IP defaults to the direct TCP peer. If the Gateway sits behind proxies, set `ARTICLE_TRUSTED_PROXIES` to the comma-separated CIDRs of only your trusted ingress hops. Require ingress to overwrite or append the actual peer to X-Forwarded-For. The Gateway walks that chain from the right. Never trust arbitrary clients or an entire user network. A proxy, VPN or NAT address can represent many readers.

GET /api/v1/admin/activity/opens?article_id=abc&offset=0 requires the private network, activity.read and users.read. On demand it pages through the newest 10,000 verified opens in the last 24 hours in groups of 25. The response omits identities and session keys. Only signed-in status and time remain when no detailed permission was given or the address has expired. An optional location is shown only when the masked public prefix matches. No GPS or exact handset model is inferred. The staff view hides details after two minutes and logs the staff account and article for access auditing.

The browser choice is off by default. A user can enable it at /cookies. Article diagnostics use reported device family and major OS and browser versions. The v2 consent also covers a broad referral category. The browser sends only a label, checked again by the Gateway and Activity. Existing v1 choices do not authorize this new category. A missing source is not direct traffic. Old reads cannot be backfilled. Network prefixes are shortened to IPv4 /24 or IPv6 /48. Missing, internal and loopback addresses do not identify cities. Network hints are untrusted, especially if a proxy passes through caller-supplied forwarding headers.

## Local GeoIP

Leave `ACTIVITY_GEOIP_PIPELINE` unset to disable enrichment. To enable it on a local rehearsal cluster, run the following from the backend root. Use a free pipeline name or verify that the existing definition matches before applying it.

```sh
curl -fsS -X PUT http://127.0.0.1:9200/_ingest/pipeline/monkeys-article-geo-v1 -H 'Content-Type: application/json' --data-binary @scripts/monkeys-article-geo-v1.json
curl -fsS http://127.0.0.1:9200/_ingest/geoip/stats
curl -fsS -X POST http://127.0.0.1:9200/_ingest/pipeline/monkeys-article-geo-v1/_simulate -H 'Content-Type: application/json' -d '{"docs":[{"_source":{"network_prefix":"81.2.69.0"}},{"_source":{"network_prefix":"10.0.0.0"}},{"_source":{}}]}'
```

Elasticsearch can download and refresh its databases when the GeoIP downloader is enabled and allowed outbound access. Wait for `GeoLite2-City.mmdb` on every ingest node. Confirm the public sample resolves and the private and empty samples have no location. Set `ACTIVITY_GEOIP_PIPELINE=monkeys-article-geo-v1` for Activity and recreate that service. To roll back, unset it and recreate Activity before removing the pipeline.

Lookups run locally on masked public prefixes for new opted-in opens. Country and city are approximate and either may be absent. Missing or expired data leaves the open intact. If Elasticsearch explicitly rejects a missing pipeline, Activity retries the same create-only receipt once without enrichment. Monitor downloader failures, expired databases and Activity warnings. No historical reads are rewritten.

## Article stats

An aggregation on `_index` first finds activity indices for the requested article, including legacy daily indices. It can use the Elasticsearch shard request cache without storing a second copy of analytics. The full report runs only on matching indices. Truncated or oversized index lists fall back to the original wildcard. Both searches share the Gateway deadline. Timeouts and shard failures return a retryable error. A zero count requires a successful search.

References include [shard sizing](https://www.elastic.co/docs/deploy-manage/production-guidance/optimize-performance/size-shards), [snapshot and restore](https://www.elastic.co/docs/deploy-manage/tools/snapshot-and-restore) and the [GeoIP processor](https://www.elastic.co/docs/reference/enrich-processor/geoip-processor).

## Gateway readiness

Route traffic after `GET /healthz` returns 200. The Gateway checks Blog and Activity on their existing gRPC channels. While either service initializes, the probe returns 503 with a retry interval. Stats requests also distinguish temporary dependency failures from missing articles. A 503 does not represent a zero count.

## Staff reporting

The private staff desk uses `GET /api/v1/admin/activity?range=7d`. Only the Admin role has `activity.read`. Keep all admin routes blocked on public ingress. Private proxies must forward the original client IP. The Gateway rejects nonlocal peers and public or malformed addresses in the forwarding chain. The separate Overview endpoint omits unavailable panels and sets `partial` if other panels succeeded.

The query reads monthly activity indices and counts only receipt-backed events. Windows are rolling 24 hours, 7 days or 30 days. Buckets use UTC, so the first and last buckets may be partial. Reader counts estimate distinct monthly aliases and can count someone twice across a month boundary. Reading times use recorded durations only. Browser, operating system and device breakdowns cover optional diagnostics. The dashboard does not return raw events or reader identifiers.

Add `&article_id=lxd9so` to restrict both opens and durations to one exact article ID. The response echoes the ID. Upgrade Activity before Gateway, then the staff desk. Each consumer rejects a missing or mismatched article ID to prevent site totals appearing in an article report. Empty results mean no matching reads in this window. This query does not check whether the post exists or increment its read count.

The verified report skips legacy daily indices because receipt-backed reads began with the monthly writer. Preserve the monthly `activity-events_YYYY-MM` naming during restores. The staff article summary separately returns `historical_opens` for the selected range and optional article ID. This count covers `read_blog` lookups without an `r1-` receipt, excluding records flagged as bots. The count-only query checks daily and monthly indices in the relevant UTC months. A missing count means unavailable, including on timeout or partial shard failure. A successful empty count is zero.

Legacy lookups can include server requests or link previews. They contribute no reader, timing, audience or reward metrics. Public article stats already include both methods in the lifetime read count. Changing the staff range does not change that public total. Trending and discussion reporting are unchanged.

The LAN-only `/api/v1/admin/activity/readers` route requires both activity and user read access. It accepts the same article and range filters plus an optional exact account ID. The companion `/activity/readers/search?q=...` resolves active users by name or username. The Gateway joins names by ID in one batch and strips internal join IDs from the legacy public active-users response. Deploy the Gateway before the updated User service, then the staff desk. Until the User service returns join keys the named report is unavailable.

The top ten rank signed-in accounts by the number of recorded reads of at least ten seconds, then by opens. Identical scores sort by account key. Counts are estimates across shards. Missing or deleted profiles are omitted. This report does not verify unique people or eligibility for a prize. Use a separate review before granting rewards. A reader lookup returns totals only, with no account-level source, network, device or location data.

For a single article, signed-in opens have a nonempty account ID. The remaining opens are signed out. Reader estimates and opted-in device, major version and network type counts are available for each group. Public IP networks and approximate location counts span both groups and require at least three estimated reader aliases per bucket. Network results require an already masked prefix. Local traffic has no public location. Geographic fields require the optional ingest pipeline above. Breakdowns are bounded to top buckets.

## Traffic sources across Monkeys

The website has a separate **Share traffic sources across Monkeys** choice on the cookies page. A foreground visit of at least 1.5 seconds can send one small JSON request to `POST /api/v2/activity/referrals`. The browser and Gateway respect Do Not Track and Global Privacy Control. Private actions such as signing in, managing an event or accepting a group invite are excluded. Source labels are reported by the client and are estimates. A missing referrer is recorded as **Direct or unknown**.

The Gateway determines sign-in state and forwards a validated event to Activity. Each visit uses an independent random ID, with create-only writes for retry safety in the current UTC monthly index. The `page_referral` document contains a timestamp, source label, destination section, signed-in flag and optional SHA-256 hash of the section and content identifier. The hash enables lookup and is not a secret. There is no account ID, IP address, raw referrer or search query in the document. Keep these visits separate from read receipts, rankings, verified unique readers and reward eligibility.

Only staff with `activity.read` on the trusted network can query `GET /api/v1/admin/activity/referrals`. It accepts `range` (24h, 7d or 30d), optional `section` and optional `item` within that section. The staff desk resolves pasted links locally and displays source and destination totals with a signed-in breakdown. Group posts retain their Article or Discussion destination. A visit from the group page shows **Monkeys / Groups**. Studio groups visits by tool. Profiles and search have section counts only.

Roll out Activity before the Gateway, then the website and staff desk. Existing records remain unchanged. To verify locally, enable sharing and navigate from a group to a discussion. Filter Traffic sources by that discussion ID, then turn sharing off and repeat. Only the first visit should appear. Confirm the article stats and landing order are unaffected.
