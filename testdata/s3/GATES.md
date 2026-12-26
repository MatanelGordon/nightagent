# Gates: sources phase 2, p2-s3

- [x] SigV4 matches AWS's published single-chunk worked examples and encodes object names byte-for-byte.
      CHECK: make test-only TESTS="TestS3Sign"
- [x] The standard-library S3 client and in-process fake cover paginated listings, encoded names, conditional PUT and DELETE, retries, and secret-free errors.
      CHECK: make test-only TESTS="TestS3Client"
- [x] The S3 kind passes the shared source contract with and without conditional writes, and two instances divide claims exactly once.
      CHECK: make test-only TESTS="TestSourceContract TestS3Source TestS3TwoInstances"
- [x] A source-pinned MinIO container passes the live S3 test and cleans up its container and volume.
      CHECK: sh testdata/s3/e2e.sh
- [x] The S3 guide, example configuration, and optional S3 live workflow describe and exercise the shipped surface.
      CHECK: test -s docs/SOURCES-S3.md && rg -q '^# sources:' nightagent.example.yaml && rg -q 'workflow_dispatch' .github/workflows/s3-live.yml
- [x] Dependencies and licences are unchanged, and the branch binary grows by at most 1 MiB from origin/feat/sources.
      CHECK: sh testdata/s3/size-check.sh
- [x] The complete repository test suite passes.
      CHECK: make test
- [x] Go sources are formatted and vet clean.
      CHECK: test -z "$(gofmt -l $(git ls-files '*.go' | grep -v '^vendor/'))" && go vet ./...
