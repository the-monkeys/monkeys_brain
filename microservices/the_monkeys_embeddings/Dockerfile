# syntax=docker/dockerfile:1
FROM python:3.12-slim-bookworm@sha256:44cf1793efa7c7a476bb0f2cff81443f4a072c90c1cb127e2924933daa3e8c64 AS build
WORKDIR /build
COPY microservices/the_monkeys_embeddings/requirements.lock /build/requirements.lock
RUN python -m pip install --no-cache-dir --no-compile --only-binary=:all: --no-deps --target=/runtime -r /build/requirements.lock && \
    PYTHONPATH=/runtime python -m pip check
COPY tools/local-topic-embeddings/prepare.py tools/local-topic-embeddings/model.lock.json /build/tools/local-topic-embeddings/
RUN python /build/tools/local-topic-embeddings/prepare.py --cache /models

FROM python:3.12-slim-bookworm@sha256:44cf1793efa7c7a476bb0f2cff81443f4a072c90c1cb127e2924933daa3e8c64 AS runtime
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1 \
    PYTHONPATH=/app:/runtime HF_HUB_OFFLINE=1 TRANSFORMERS_OFFLINE=1 \
    OMP_NUM_THREADS=1 OPENBLAS_NUM_THREADS=1 MKL_NUM_THREADS=1 NUMEXPR_NUM_THREADS=1
RUN groupadd --gid 1001 monkeys && useradd --uid 1001 --gid 1001 --no-create-home monkeys
WORKDIR /app
COPY --from=build /runtime /runtime
COPY --from=build /models /models
COPY common/topicembeddings/model.py /app/common/topicembeddings/model.py
COPY tools/local-topic-embeddings/model.lock.json /app/tools/local-topic-embeddings/model.lock.json
COPY microservices/the_monkeys_embeddings/app.py /app/microservices/the_monkeys_embeddings/app.py
USER 1001:1001
EXPOSE 19259
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD ["python", "-c", "import urllib.request; urllib.request.urlopen('http://127.0.0.1:19259/healthz', timeout=3).read()"]
ENTRYPOINT ["python", "-m", "microservices.the_monkeys_embeddings.app"]
