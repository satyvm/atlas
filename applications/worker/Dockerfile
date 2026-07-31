FROM python:3.12.13-alpine3.24 AS builder
WORKDIR /app
COPY pyproject.toml ./
COPY src/ ./src/
# Runtime dependency constraints are centralized in pyproject.toml.
# hadolint ignore=DL3013
RUN pip install --no-cache-dir --prefix=/install .

FROM python:3.12.13-alpine3.24
RUN addgroup -S worker && adduser -S -G worker worker
COPY --from=builder /install /usr/local
COPY src/ /app/src/
WORKDIR /app
ENV PYTHONPATH=/app/src
USER worker
EXPOSE 8081
HEALTHCHECK --interval=5s --timeout=3s --retries=5 CMD ["python", "-c", "import urllib.request; urllib.request.urlopen('http://localhost:8081/metrics', timeout=2)"]
ENTRYPOINT ["python", "-m", "worker"]
