# Activity pipeline implementation plan

**Goal**

Keep one sender for activity.track and one Gateway source for request metadata, while counting actual article opens.

**Architecture**

Authz and Blog construct their own actions and call a shared Go function. The existing RabbitMQ connection manager delivers to Activity. The Gateway owns request extraction and typed conversions. Article reporting passes a deliberately smaller set of fields.

**Tech stack**

Go 1.26.1, Gin, protobuf structs, JSON, RabbitMQ, Elasticsearch, Next.js.

**Spec** · 27 December 2026

Reduce duplicated code and binary cost without changing the Activity channel, the landing page policy or Trending. Test locally on codex/analytics-trusted-reads in each repository. No pushes.

## Global constraints

Reuse existing dependencies and infrastructure. No new service, listener, queue, consumer or protobuf changes.
Retain security and rate-limit address semantics. No phone, raw IP, device fingerprint or full user agent in article analytics. Optional diagnostics require a disclosed opt-in.
Use local data only. Stop only test resources started by this run. Use GorillaGigabytes for local commits.

## Review focus

- A broker retry must use the same payload and event identity.
- Missing and private addresses must never become a fabricated city.
- Blog, Authz, Event and Group platform enums or strings must retain their wire values.
- A retry after a month boundary must hit the original article document. Resuming a tab must not double-count time.
- Server fetches, bots, hidden tabs and denied requests must leave reads unchanged.

---

### Task 1. One RabbitMQ sender

**Files** `common/activity/publish.go`, `common/activity/publish_test.go`, under `microservices/` edit `the_monkeys_blog/internal/services/service.go`, `the_monkeys_authz/internal/services/services.go`, `the_monkeys_activity/internal/messaging/consumer.go`.

- [x] Test with a fake PublishMessage that checks exchange, routing key, JSON decoding into TrackActivityRequest, errors and bounded attempts. Run `go test ./common/activity` and confirm missing sender.
- [x] Implement `Publish(p Publisher, exchange string, event *pb.TrackActivityRequest) error` with a narrow PublishMessage interface, one JSON marshal and a shared RoutingKey. Reuse ConnManager reconnect. Keep async error handling in one helper. Import the same constant at QueueBind. Do not change notification or other message senders.
- [x] Run `go test -p 1 ./common/activity ./microservices/the_monkeys_{authz,blog}/internal/services ./microservices/the_monkeys_activity/...` expanding the two paths individually in PowerShell. Check one remaining literal in production. Commit the sender locally.

### Task 2. One Gateway request capture

**Files** under `microservices/the_monkeys_gateway/` edit `utils/utils.go`, add `utils/client_info.go` and `utils/client_info_test.go`. Replace duplicate converters in `internal/auth/routes.go`, `internal/blog/{handler,routes,article_activity}.go`, `internal/groups/{client,groupevents}.go`, `internal/events/client.go`.

- [x] Capture a Gin request twice. Assert consistent visitor, session, device and platform values, distinct requests, correct bot and opt-out behavior, and no raw address in the article projection. Confirm the new helper tests fail before implementation.
- [x] Reuse `GetClientInfo(*gin.Context) ClientInfo` once per request. Centralize typed Auth, Blog, Group and Event mappings, with a single Event mapping for both routes. Keep the article projection separate from broad authentication data and keep admin authorization independent.
- [x] Run `go test -p 1 ./microservices/the_monkeys_gateway/utils ./microservices/the_monkeys_gateway/internal/...` and compare stripped linux/amd64 sizes with identical build flags. Commit the Gateway refactor locally.

### Task 3. Verify delivery and regression boundaries

**Files** `microservices/the_monkeys_activity/internal/database/{elasticsearch,article_activity_test}.go`, `microservices/the_monkeys_gateway/internal/blog/article_activity_test.go`, frontend `apps/the_monkeys/src/app/blog/components/ArticleActivity.test.tsx`.

- [x] Test replay at UTC rollover, suppressed reads, consent and longer visible duration after backgrounding. Confirm current duration retry fails before adding an atomic maximum update to the monthly read-duration document.
- [x] Run the focused Go, frontend and homepage suites. Exercise the local Next.js and Go builds in the inbuilt browser at mobile, tablet and desktop widths. Compare GET stats before and after article render, open, reload and exit. Confirm queue delivery into the monthly index, legacy results, latest and Trending eligibility.
- [x] Record actual binary deltas, local results and remaining limits. Commit verified fixes locally. Leave PRs, remotes, running user services and production alone.

## Local verification

The relevant 24 Go packages, 388 web tests and the web TypeScript check passed. A live local test with RabbitMQ and Elasticsearch covered stats reads, signed-in and guest article views, same-window reloads, optional diagnostics and homepage eligibility. A separate React Query regression covers focus revalidation and a timer test covers the 30-minute cap. The four stripped Linux binaries together decreased by 24 KiB. The Gateway increased by 32 KiB.

Wait for Blog and Activity gRPC readiness before routing traffic. The temporary test Gateway returned errors while dependencies were starting. Backup distribution time and the optional local GeoIP pipeline remain unmeasured. See [release notes](../../article-analytics.md).
