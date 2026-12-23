# Orbiter on Monkeys

Orbiter is optional. Leaving the tenant unset disables the worker and inbox. The public selector returns an empty list. No publisher, extension, webhook or new container is needed.

## Configuration

Apply migration 27 in the existing application database before activation. Use the existing primary database configuration and the same PostgreSQL SSL mode as the public catalog.

| Server process | Environment | Value |
| --- | --- | --- |
| Blog and Gateway | `ORBITER_TENANT_ID` | Stable, unique namespace for this Orbiter client and workspace. Use a fresh namespace if the client or workspace changes. |
| Blog, Gateway and Next.js server | `ORBITER_EDITOR_ACCOUNT_ID` | One authorized Monkeys account ID. The gateway enforces the identity from its authenticated session. |
| Blog only | `ORBITER_URL` | Orbiter origin without a path. Use HTTPS on a private network. Plain HTTP is limited to loopback on the same host or network namespace. |
| Blog only | `ORBITER_API_KEY` | Private tenant key injected by the service secret manager. Keep it out of shared env files, public variables and browser code. |

Use an Orbiter version supporting visible-only reads and the tenant visibility stream. A missing endpoint prevents sync. Check that Blog can reach the correct host from its own network namespace.

## Editorial workflow

1. Open /orbiter/inbox as the editor. This reads private reference metadata only. Summary-only sources cannot be linked.
2. Check the source, attribution and reuse permissions. Write and publish an original article with citations and permitted media through the existing Monkeys editor.
3. Link the published article ID in the inbox. A link only selects the editor's own public article for /orbiter. Removing the link has no effect on its original publication. Use normal editorial takedown controls if an original article itself requires withdrawal.

The public feed uses the anonymous catalog and its moderation checks. Each story keeps its existing canonical URL and sitemap entry. The Orbiter collection is indexable only with eligible stories. No captured text or private source URL is served from this feed.

## Recovery

Blog saves the two opaque cursors and private rows in one transaction. It polls every five seconds while idle, drains a backlog in bounded pages and backs off on failure. A visible-only scan covers initial data and missed grants every 30 minutes. Stale checkpoints suppress the desk and collection after five minutes. A withdrawn or superseded record loses its selection. Restoration requires a fresh review.

To test the database path, set `ORBITER_TEST_DATABASE_URL` to a disposable PostgreSQL database and run `go test ./microservices/the_monkeys_blog/internal/orbiter ./microservices/the_monkeys_gateway/internal/blog`. The isolated live grant test requires a disposable tenant. Never point tests at production.
