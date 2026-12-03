# Semantic model container

Deliver the missing private Linux amd64 model service so dev can exercise the
same enabled semantic feature intended for production. This does not guarantee
classification accuracy, search rankings, traffic or revenue.

Use the existing pinned MiniLM ONNX assets, preprocessing and strict request
limits. Extract their reusable encoder from the local helper rather than change
model identity or duplicate inference logic. Preserve the local helper contract.

Run one model process behind a production WSGI server, with bounded requests and
concurrency, a startup inference check and readiness endpoint. Package verified
assets in the image; runtime must not download files. Log neither request text
nor exception contents. Run as non-root with a read-only root filesystem and
explicit CPU/memory/process limits.

Wire the model into the existing single root Compose file and the existing
workflow-generated registry configuration,
without a published model port or changes to PostgreSQL, Elasticsearch, MinIO,
queues, user content or other products. Wire the existing blog inference adapter
to that private service. Add a GitHub image workflow and package the existing
definition/mapping CLI in the blog image, since release images do not contain Go
source or a compiler. Keep reviewed topic definitions explicit;
do not invent production IDs or silently seed a taxonomy.

The operator supplies the existing API origin, PostgreSQL TLS configuration and
private signing key. Dev can use the documented trial thresholds to evaluate
real behavior; those values remain unapproved for production. The guide must
separate installing the model service from applying migrations, provisioning the
definition alias, reviewing meanings and enabling the classifier.

Alternatives: an independently configured native Elasticsearch inference service
would require different provisioning and validation. A host Python service would
require manual host dependency/lifecycle management. The owner explicitly chose
the dedicated container and immediate implementation.

Verification: regression tests for the old local helper; real HTTP contract tests;
real pinned-model inference in the built Linux container; identity, finite 384D
vectors, overflow rejection, no model host port, runtime identity/limits and
measured image/RAM footprint. Exercise the existing Go provider against it and
the enabled worker in disposable Monkeys-only infrastructure. Preserve source
data and other projects. Record failures and limitations, then commit and push
with GorillaGigabytes. The owner subsequently explicitly requested PR creation;
create it after verification, and never merge it.
