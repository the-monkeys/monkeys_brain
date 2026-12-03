# Semantic Model Container Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Deliver and verify the missing container deployment for enabled semantic topics.

**Architecture:** Share the pinned encoder with the local helper. Serve inference
through one bounded private WSGI process, publish a verified image and wire the
existing blog adapter through the existing root Compose service/network definitions.

**Tech Stack:** Python, ONNX Runtime, Waitress, Docker Compose, existing Go CLI.

**Spec:** docs/superpowers/specs/2026-12-03-semantic-model-container-design.md

## Global Constraints

- Linux amd64, pinned MiniLM identity, 384 dimensions, 256-token rejection.
- No runtime downloads, input logging, published inference port or production writes.
- Preserve existing services, topic IDs, follows, content and staged mobile work.
- No traffic guarantees; no production-approved classification thresholds implied.

## Review Focus

- Malformed lengths, oversized and duplicate JSON, unknown paths/methods fail closed.
- Encoder exceptions and invalid vectors cannot leak inputs or report readiness.
- Shutdown, concurrency and health checks cannot load multiple model copies.
- Missing private configuration/resources must not silently provision or overwrite data.
- Image packaging includes required lock files despite root Dockerignore exclusions.

### Task 1: shared encoder and production HTTP service

**Files:** common/topicembeddings/model.py; tools/local-topic-embeddings/server.py;
microservices/the_monkeys_embeddings/app.py and test_app.py.

**Interfaces:** create_app(encoder, endpoint_id) returns a WSGI callable; the
existing inference metadata and POST response shapes remain compatible.

- [x] Add contract tests for metadata, health, valid inference and bounded failures.
- [x] Run tests and observe failure because the production app is absent.
- [x] Extract the unchanged encoder and implement the bounded WSGI app/startup.
- [x] Run new tests and the complete existing local-helper Python suite.

### Task 2: image, private Compose integration and release tooling

**Files:** microservices/the_monkeys_embeddings/Dockerfile and requirements lock;
docker-compose.yml; .github/workflows/build-and-push.yml;
.github/workflows/topic-embeddings.yml;
microservices/the_monkeys_blog/Dockerfile; deployment documentation.

**Interfaces:** private model metadata/inference endpoint; existing topic-senses CLI.

- [x] Build the model image and blog operator binary, fixing reproducible build failures.
- [x] Run real HTTP/provider probes, asset tamper and bounds checks in Linux.
- [x] Verify Compose networking, non-root execution and resource limits; measure size/RAM.
- [x] Document exact enabled dev setup, required reviewed definitions and rollback.

### Task 3: enabled integration and delivery

- [x] Exercise the actual enabled worker against isolated Monkeys-only data.
- [x] Verify classification, abstention and preservation; record quality limitations.
- [x] Review the whole branch, address important failures and rerun relevant checks.
- [x] Commit and push with GorillaGigabytes, then create the explicitly requested PR. Never merge it.
