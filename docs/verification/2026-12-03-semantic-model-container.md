# Semantic model container verification — 3 December 2026

## Delivered behavior

The original release could call a model but did not deploy one. This follow-up
adds a private Linux amd64 model service directly to the existing root Compose
file and workflow-generated registry configuration, shares the pinned encoder
with the local helper, and packages the definition CLI in the blog image.
Development uses the normal single-file Compose command; classification and
rollback are controlled by the existing private environment flag.
No dev or production server was accessed or changed for this verification.

## Container checks

- Model and matching blog images built successfully.
- Real model verification passed in a non-root, read-only, network-disabled
  container with no host port, a one-CPU quota and a 256 MiB memory/swap cap.
- Correct pinned model identity, finite normalized 384-dimensional embeddings,
  two clear meaning rankings, duplicate/invalid input rejection and the exact
  256/257-token boundary passed. The maximum valid 16-input batch passed.
- Tampered assets were rejected. The request sentinel was absent from both
  stdout and stderr service logs.
- Final model image: 456,006,187 bytes (about 456 MB / 435 MiB uncompressed).
- Recorded maximum valid batch: 1,344.72 ms. Peak process resident memory:
  148,144 KiB (about 145 MiB); Docker's later group observation: 78.46 MiB.
  These are local Linux-container measurements, not production capacity claims.
- Actual `topic-senses --mapping` ran inside the final blog image with network
  disabled and no source checkout, producing clean JSON with the correct alias
  and 384D vector mapping.

## Enabled worker integration

`TestEnabledWorkerWithContainerModel` passed in 47.21 seconds against fresh owned
PostgreSQL, Elasticsearch 8.16.1 and real model containers. The anonymous public
gateway was an explicit HTTP fixture, not the deployed gateway.

It verified two clear article meanings, unclear-input abstention, signed derived
projections, original body/unknown blocks/tags/ownership preservation, unchanged
legacy topic/category, and no classification of private/restricted fixtures.
It did not register users or touch existing application data. This is not an
exhaustive roles/permissions certification or a production-content quality review.

## Regression and configuration checks

- Six production-service Python tests passed, including model failure/readiness
  recovery, invalid vector handling and privacy-safe failure output.
- All thirteen existing local-helper Python regressions passed.
- Go regression packages passed: `common/topicsemantics`, `common/topicvectors`,
  blog `internal/topicenrichment`, and blog `cmd/topic-senses`.
- Installed CLI configuration regression reproduced the source-root failure
  before the fix and passed after explicit environment mode was added.
- Actual root Compose startup passed: the model became healthy and an HTTP probe
  using the blog service network/environment received valid model metadata and
  a finite 384D embedding. The probe used an existing image as an HTTP client; it
  did not start a second model or the full backend stack.
- Root plus workflow-generated registry configuration validated with no duplicate
  service/container names. The blog retained its application network, the model
  had no host port, and model health did not block ordinary blog startup.
- Fixture-only image/subnet selection and a separate project directory isolated
  the Compose test; the real checkout private `.env` was never overwritten.

## Independent review and corrections

One independent whole-branch review requested changes. All nine findings were
addressed: installed CLI environment loading, pinned NumPy in CI, nonblocking blog
startup, truthful model readiness/recovery, environment-flag rollback, PostgreSQL
TLS/loopback instructions and startup waiting, publishing the exact tested image,
owned fixture-volume cleanup, and inspection of stderr for input-log checks.
The readiness fixes were verified RED→GREEN; the CLI failed both its native
regression and actual image mapping before the fix, then passed.

Decisions: bundle the operator CLI with the existing blog image rather than add
an administration image (small blog-image size increase); use an explicitly
verified unused test subnet after Docker exhausted default pools (no network
pruning); follow the owner's immediate implementation instruction in an isolated
branch, with independent review before release. No code-review minors deferred.


### Correction to the first Compose delivery

The first PR version put model wiring only in additional Compose overrides. That
was insufficient for the owner's existing single-root-file development workflow;
the earlier worker test used direct disposable Docker fixtures. The correction
puts the model and private blog network in root `docker-compose.yml` and the
existing registry generator. Both added override files were removed. The actual
Compose startup/private-network inference test above now guards this requirement
in CI. Example Groups/Discussions ports and public model settings are active,
while actual private environment files are unchanged.

A targeted read-only review also checked this correction. The verifier's temporary
environment now lives only under its own fixture project, model names are scoped
by Compose project, and rollback uses the normal `.env` flag with no extra file.

The first root-Compose CI run exposed a version difference: Linux Compose 5.1.3
rejected duplicate `security_opt` entries when merging the root and generated
registry definitions, while local Compose 5.6.1 accepted the merge. Reproducing
with the checksum-verified Linux 5.1.3 executable confirmed that cause. The
registry generator now explicitly replaces that list with `!override`; both
standalone and merged configurations retain exactly one `no-new-privileges`
option. Superseded PR runs are cancelled in the three build/check workflows;
non-PR publications and checks use independent concurrency groups.

## Failures and cleanup

Initial local tests encountered a sandbox loopback denial and were rerun with
authorized loopback access. The default Docker address pools were exhausted;
existing networks and host routes were inspected before selecting a disposable
subnet. Cold Elasticsearch startup exceeded the first fixture allowance, and one
early native request timed out during initialization. These failed attempts were
not counted as successful tests. The subsequent complete enabled run passed.

The fixture now permits a bounded cold start and uses a larger disposable ES
budget; this does not change any existing Elasticsearch deployment. Temporary
containers/networks are removed by exact ownership checks. The initial harness
omitted anonymous-volume removal; that cleanup was corrected, and one recorded
prior unused fixture volume was removed using mount/event ownership evidence.
Unproven volumes were left untouched rather than guessed at. No original product
volumes were removed. Other local products' containers were left running.

## Sensitive-data check

Feature paths were checked for private environment/credential files, private
keys, token patterns and literal JWTs. No matches were identified. Test signing
strings are explicitly synthetic; disposable DB passwords are generated at run
time in ignored files and never committed. Model weights are fetched and verified
during image build, not added to Git. This is a scoped check, not a certification
of all unknown secrets in repository history.

## Engineering and growth handoff

Engineering inventory remains incomplete. This delivery addresses the confirmed
missing-model deployment defect. It does not complete the separate planned
features or all operational activation work in the existing scorecard. Dev/prod
deployment and verification remain owner-operated steps; model classification
thresholds still require representative dev evaluation before production use.

Current verified production registrations, previous verified total and net
increment remain unknown. No local fixture is counted as a production user.
The owner's report of six or seven daily visitors is provisional and is not a
search-click or registration count. The existing archived Search Console daily
export covers 31 October–27 November 2026: 59 clicks and 15,401 impressions over
28 days. It is historical, not a current December baseline or an independently
repeated comparison. Source: the existing local prospect tracker's
`seo-release-20261130/gsc-daily-final-baseline.json`, inspected alongside its
operations scorecard. No new outreach, paying-customer or revenue evidence was
created by this engineering task. No traffic, ranking or revenue guarantee is made.

## Operator next step

Delivery is tracked in [the backend PR](https://github.com/the-monkeys/monkeys_brain/pull/454),
created by GorillaGigabytes. GitHub verification status is reported on that PR;
this local report does not assert a production deployment.

Review and merge the backend PR when ready, wait for the verified image publish
workflows, and follow [the enabled container deployment guide](../deploy-semantic-container-20261203.md).
The existing frontend semantic/publishing PR must also be reviewed/merged before
its main workflow publishes the corresponding frontend image. Nothing here
automatically deploys either server.
