#!/bin/sh
# Go tools for backend/.
#
#   check-backend.sh          gofmt, go vet, and the tests with the race detector (make backend)
#   check-backend.sh audit    known vulnerabilities in the Go modules the code uses (make audit)
#
# The Go toolchain runs from a pinned Docker image, so Go is not installed on
# the host. The module cache and the build cache live in two Docker volumes,
# harness-go-mod and harness-go-build, so a second run is fast.
# scripts/selftest.sh tests every failing path below.
set -eu

IMAGE='golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a'
# The vulnerability scanner of the Go project. `go run` downloads this version
# on first use and verifies it against the Go checksum database.
GO_TOOL='golang.org/x/vuln/cmd/govulncheck@v1.11.0'

mode=${1:-check}
case $mode in
  check)
    label=backend
    absent="no checks yet"
    ;;
  audit)
    label=audit
    absent="nothing to audit yet"
    ;;
  *)
    echo "usage: check-backend.sh [audit]" >&2
    exit 2
    ;;
esac

top=$(cd "$(git rev-parse --show-toplevel)" && pwd -P)
dir=$top/backend

if [ ! -d "$dir" ]; then
  echo "$label: $absent (backend/ does not exist)"
  exit 0
fi
if [ ! -f "$dir/go.mod" ]; then
  echo "$label: FAIL: backend/ exists but has no go.mod, so the Go tools have nothing to check." >&2
  exit 1
fi
# ./... does not enter a nested module, so its code would go unchecked.
nested=$(find "$dir" -mindepth 2 -name go.mod -not -path '*/testdata/*' | head -n 1)
if [ -n "$nested" ]; then
  echo "$label: FAIL: backend/ has a second go.mod at ${nested#"$top"/}. The Go tools would not check that module." >&2
  exit 1
fi

# Runs a shell command in the Go image, in backend/.
# The source is mounted read-only: a check must not change what it checks.
# The image sets GOTOOLCHAIN=local, so Go does not fetch another toolchain.
in_go() {
  docker run --rm \
    -v "$dir:/src:ro" -w /src \
    -v harness-go-mod:/go/pkg/mod -v harness-go-build:/root/.cache/go-build \
    "$IMAGE" sh -c "$1"
}

rc=0
if [ "$mode" = audit ]; then
  # govulncheck exits non-zero when the code calls a function with a known
  # vulnerability. It needs the network: it reads the database at vuln.go.dev.
  in_go "go run $GO_TOOL ./..." || rc=$?
  if [ "$rc" -ne 0 ]; then
    echo "audit: FAIL (exit $rc): govulncheck found a vulnerability the code can reach, or it could not run. Its output above says which." >&2
    exit 1
  fi
  echo "audit: ok (govulncheck found no known vulnerability that the code calls)"
  exit 0
fi

in_go '
  unformatted=$(gofmt -l .) || exit 1
  if [ -n "$unformatted" ]; then
    echo "gofmt: not formatted:"
    echo "$unformatted"
    exit 1
  fi
  go vet ./... || exit 1
  # go test exits 0 when it finds nothing to run, and a test file is not a
  # test: it can be empty, behind a build tag or in a testdata folder.
  # So ask Go which tests it finds.
  tests=$(go test -race -list "^Test" ./...) || exit 1
  if ! printf "%s\n" "$tests" | grep -q "^Test"; then
    echo "go test: found no test in backend/"
    exit 1
  fi
  # -count=1 runs the tests every time instead of replaying a stored result.
  go test -race -count=1 ./...
' || rc=$?
if [ "$rc" -ne 0 ]; then
  echo "backend: FAIL: the Go checks failed (exit $rc). If nothing above names gofmt, vet or a test, check that Docker is running." >&2
  exit 1
fi
echo "backend: ok (gofmt, go vet, go test -race)"
