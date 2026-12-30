#!/bin/sh
# Go tools for backend/.
#
#   check-backend.sh          gofmt, go vet, the tests with the race detector, and a linter (make backend)
#   check-backend.sh audit    known vulnerabilities in the Go modules the code uses (make audit)
#
# The Go toolchain runs from a pinned Docker image, so Go is not installed on
# the host. The linter has its own image. The caches live in three Docker
# volumes, harness-go-mod, harness-go-build and harness-golangci, so a second
# run is fast.
#
# The tests talk to a real RabbitMQ and a real PostgreSQL. The script starts
# both for them, from the services in compose.yaml, and removes them with
# their data when it exits.
set -eu

IMAGE='golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a'
# The linter. Its default set includes errcheck, which reports an error that is
# returned and dropped: code that compiles and that go vet accepts.
LINT_IMAGE='golangci/golangci-lint:v2.16.0@sha256:8e228091f8898f4c47250baee41ec2a45efe3a4e8d34872a3d041b05ce86ff93'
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

# The repository is the folder above this script, so `make test` needs no git.
# CDPATH is emptied for this one command: with it set, a relative cd may
# enter another folder and prints where it went, and $top would hold that.
top=$(CDPATH= cd "$(dirname "$0")/.." && pwd -P)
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

# in_go <shell command> [options for docker run...]
# Runs a shell command in the Go image, in backend/.
# The source is mounted read-only: a check must not change what it checks.
# The image sets GOTOOLCHAIN=local, so Go does not fetch another toolchain.
in_go() {
  script=$1
  shift
  docker run --rm "$@" \
    -v "$dir:/src:ro" -w /src \
    -v harness-go-mod:/go/pkg/mod -v harness-go-build:/root/.cache/go-build \
    "$IMAGE" sh -c "$script"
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

# RabbitMQ and PostgreSQL for the tests are the services from compose.yaml, so
# the tests meet the images and the settings that `docker compose up` runs.
# compose.test.yaml takes the host port away.
#
# Every run has a compose project of its own, named after the process id of
# this script. Two runs share no container, network or data, so they can go
# at the same time, and neither can remove what belongs to the other. The same
# holds for a development stack that is up. The name is unique among the
# processes of one machine, not across machines or containers that share one
# Docker daemon. -p and -f are given here, so COMPOSE_PROJECT_NAME and
# COMPOSE_FILE from the caller's shell do not apply.
project=scc-test-$$
compose() {
  docker compose -p "$project" -f "$top/compose.yaml" -f "$top/compose.test.yaml" "$@"
}
# Removes the test services of this run, their network and their data.
stop_services() {
  compose down --volumes --remove-orphans >/dev/null 2>&1 ||
    echo "backend: could not remove the test services. Remove them with: docker compose -p $project down --volumes" >&2
}
# A run that is killed cannot clean up, and its services keep running. This
# run names such stacks and leaves them alone: it cannot tell them from the
# stack of a run that is going. If the list cannot be read, the start of the
# services below fails for the same reason and says so.
others=$(docker compose ls --all --quiet 2>/dev/null | grep '^scc-test-' | grep -v -x "$project" | tr '\n' ' ' || true)
if [ -n "$others" ]; then
  echo "backend: note: other test stacks exist: $others" >&2
  echo "backend: note: each belongs to a run that is going, or was left by a run that was killed. To remove one that no run uses: docker compose -p <name> down --volumes" >&2
fi
# compose.test.yaml takes the published port of the broker away with the tag
# !reset. A Docker Compose that does not know the tag stops on it, or keeps
# the port, and the test broker then wants the port of a stack that runs.
if ! rendered=$(compose config rabbitmq 2>&1); then
  printf '%s\n' "$rendered" >&2
  echo "backend: FAIL: Docker Compose cannot read compose.yaml together with compose.test.yaml. The second file needs a Compose that knows the tag !reset: update Docker." >&2
  exit 1
fi
case $rendered in
*published:*)
  echo "backend: FAIL: this Docker Compose did not apply the tag !reset of compose.test.yaml, so the test broker would publish a port. Update Docker." >&2
  exit 1
  ;;
esac
trap stop_services EXIT
# Without these a signal ends dash at once, and the EXIT trap does not run.
# HUP is what a closed terminal sends.
trap 'exit 129' HUP
trap 'exit 130' INT TERM
# Process ids are used again. This removes what a killed run with the same id
# may have left, so that the services below start empty.
stop_services
# --wait returns when the healthcheck of every service passes, and fails when
# one does not.
if ! compose up --detach --wait rabbitmq postgres; then
  compose logs --tail 20 rabbitmq postgres >&2 || true
  echo "backend: FAIL: RabbitMQ or PostgreSQL for the tests did not start or did not become healthy. Their last log lines are above. Check that Docker is running." >&2
  exit 1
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
  # A test that waits for ever ends here with the stacks of what waits.
  # Without the limit Go gives it ten minutes.
  go test -race -count=1 -timeout 3m ./...
' --network "${project}_default" \
  -e TEST_AMQP_URL=amqp://guest:guest@rabbitmq:5672/ \
  -e 'TEST_DATABASE_URL=postgres://scc:scc@postgres:5432/scc?sslmode=disable' || rc=$?
if [ "$rc" -ne 0 ]; then
  echo "backend: FAIL: the Go checks failed (exit $rc). If nothing above names gofmt, vet or a test, check that Docker is running." >&2
  exit 1
fi

# The linter has its own image. It needs no network: the modules are in the cache by now.
docker run --rm --network none \
  -v "$dir:/src:ro" -w /src \
  -v harness-go-mod:/go/pkg/mod -v harness-go-build:/root/.cache/go-build \
  -v harness-golangci:/root/.cache/golangci-lint \
  "$LINT_IMAGE" golangci-lint run ./... || rc=$?
if [ "$rc" -ne 0 ]; then
  echo "backend: FAIL: the linter reported a problem or did not run (exit $rc)." >&2
  exit 1
fi
echo "backend: ok (gofmt, go vet, go test -race, golangci-lint)"
