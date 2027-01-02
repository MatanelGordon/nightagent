#!/bin/sh
set -eu

minio_commit=0d7408fc9969caf07de6a8c3a84f9fbb10a6739e
image="nightagent-minio-e2e:${minio_commit}"
container="nightagent-s3-e2e-$$"
volume="nightagent-s3-e2e-$$"
port="${NIGHTAGENT_S3_LIVE_PORT:-18201}"
access_key=nightagent-live
secret_key=nightagent-live-secret
bucket=nightagent-live

cleanup() {
  docker rm -f "${container}" >/dev/null 2>&1 || true
  docker volume rm -f "${volume}" >/dev/null 2>&1 || true
}
trap cleanup EXIT HUP INT TERM

if ! docker image inspect "${image}" >/dev/null 2>&1; then
  docker build ${NIGHTAGENT_JOBS:+--build-arg "GOMAXPROCS=$NIGHTAGENT_JOBS"} --build-arg "MINIO_COMMIT=${minio_commit}" --tag "${image}" --file testdata/s3/Dockerfile testdata/s3
fi
docker volume create "${volume}" >/dev/null
docker run --detach --name "${container}" \
  --publish "127.0.0.1:${port}:9000" \
  --env "MINIO_ROOT_USER=${access_key}" \
  --env "MINIO_ROOT_PASSWORD=${secret_key}" \
  --volume "${volume}:/data" \
  "${image}" server /data --address :9000 >/dev/null

ready=0
attempt=0
while [ "${attempt}" -lt 90 ]; do
  if curl --fail --silent --max-time 2 "http://127.0.0.1:${port}/minio/health/ready" >/dev/null; then
    ready=1
    break
  fi
  attempt=$((attempt + 1))
  sleep 1
done
if [ "${ready}" -ne 1 ]; then
  docker logs "${container}"
  exit 1
fi

NIGHTAGENT_S3_LIVE_ENDPOINT="http://127.0.0.1:${port}" \
  NIGHTAGENT_S3_LIVE_ACCESS_KEY="${access_key}" \
  NIGHTAGENT_S3_LIVE_SECRET_KEY="${secret_key}" \
  NIGHTAGENT_S3_LIVE_BUCKET="${bucket}" \
  make test-only TESTS="TestS3Live"
