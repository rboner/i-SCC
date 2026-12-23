#!/bin/sh
# Go checks for backend/: gofmt, go vet, and the tests with the race detector.
#
# The Go toolchain runs from a pinned Docker image, so Go is not installed on
# the host. The module cache and the build cache live in two Docker volumes,
# harness-go-mod and harness-go-build, so a second run is fast.
# scripts/selftest.sh tests every failing path below.
set -eu

IMAGE='golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a'

top=$(cd "$(git rev-parse --show-toplevel)" && pwd -P)
dir=$top/backend

if [ ! -d "$dir" ]; then
  echo "backend: no checks yet (backend/ does not exist)"
  exit 0
fi
if [ ! -f "$dir/go.mod" ]; then
  echo "backend: FAIL: backend/ exists but has no go.mod, so the Go tools have nothing to check." >&2
  exit 1
fi
# go test passes when there is nothing to test.
if [ -z "$(find "$dir" -name '*_test.go' | head -n 1)" ]; then
  echo "backend: FAIL: backend/ has no _test.go file, so go test would pass without testing anything." >&2
  exit 1
fi

# The source is mounted read-only: a check must not change what it checks.
# The image sets GOTOOLCHAIN=local, so Go does not fetch another toolchain.
rc=0
docker run --rm \
  -v "$dir:/src:ro" -w /src \
  -v harness-go-mod:/go/pkg/mod -v harness-go-build:/root/.cache/go-build \
  "$IMAGE" sh -c '
    unformatted=$(gofmt -l .) || exit 1
    if [ -n "$unformatted" ]; then
      echo "gofmt: not formatted:"
      echo "$unformatted"
      exit 1
    fi
    go vet ./... && go test -race ./...
  ' || rc=$?
if [ "$rc" -ne 0 ]; then
  echo "backend: FAIL: the Go checks failed (exit $rc). If nothing above names gofmt, vet or a test, check that Docker is running." >&2
  exit 1
fi
echo "backend: ok (gofmt, go vet, go test -race)"
