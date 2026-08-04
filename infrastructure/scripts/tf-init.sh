#!/usr/bin/env bash
set -euo pipefail

PROJECT_ID="${1:-$(gcloud config get-value project 2>/dev/null)}"
REGION="${TF_STATE_REGION:-us-central1}"

if [[ -z "${PROJECT_ID}" || "${PROJECT_ID}" == "(unset)" ]]; then
  echo "ERROR: pass a GCP project ID or set one with gcloud config set project" >&2
  exit 1
fi

for command_name in gcloud terraform; do
  if ! command -v "${command_name}" >/dev/null 2>&1; then
    echo "ERROR: ${command_name} is required" >&2
    exit 1
  fi
done

BUCKET_NAME="${PROJECT_ID}-atlas-tfstate"

if ! gcloud storage buckets describe "gs://${BUCKET_NAME}" --project "${PROJECT_ID}" >/dev/null 2>&1; then
  gcloud storage buckets create "gs://${BUCKET_NAME}" \
    --project "${PROJECT_ID}" \
    --location "${REGION}" \
    --uniform-bucket-level-access
fi

gcloud storage buckets update "gs://${BUCKET_NAME}" --versioning

LIFECYCLE_FILE="$(mktemp)"
trap 'rm -f "${LIFECYCLE_FILE}"' EXIT
printf '%s\n' '{"rule":[{"action":{"type":"Delete"},"condition":{"daysSinceNoncurrentTime":30}}]}' >"${LIFECYCLE_FILE}"
gcloud storage buckets update "gs://${BUCKET_NAME}" --lifecycle-file="${LIFECYCLE_FILE}"

terraform -chdir=infrastructure/terraform init \
  -backend-config="bucket=${BUCKET_NAME}" \
  -backend-config="prefix=atlas/terraform/state"

echo "Terraform state backend ready: gs://${BUCKET_NAME}/atlas/terraform/state"
