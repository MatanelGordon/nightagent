FROM golang:1.24-bookworm AS build

ARG MINIO_COMMIT=0d7408fc9969caf07de6a8c3a84f9fbb10a6739e
WORKDIR /src
RUN git clone --filter=blob:none https://github.com/minio/minio.git /src \
    && git checkout --detach "${MINIO_COMMIT}" \
    && test "$(git rev-parse HEAD)" = "${MINIO_COMMIT}"
# The CPUs the build may use; testdata/s3/e2e.sh passes it on from scripts/heavy-lock.sh.
ARG GOMAXPROCS
RUN CGO_ENABLED=0 go build -trimpath -o /out/minio .

FROM debian:12-slim
COPY --from=build /out/minio /usr/local/bin/minio
ENTRYPOINT ["/usr/local/bin/minio"]
