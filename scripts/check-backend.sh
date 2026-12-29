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
# The tests talk to a real RabbitMQ. The script starts one for them, from the
# service in compose.yaml, and removes it with its data when it exits.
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

# The RabbitMQ for the tests is the service from compose.yaml, so the tests
# meet the image and the settings that `docker compose up` runs. It gets a
# project name of its own: no container, port or data is shared with a
# development stack that is up. compose.test.yaml takes the host port away and
# names the network. -p and -f are given here, so COMPOSE_PROJECT_NAME and
# COMPOSE_FILE from the caller's shell do not apply.
compose() {
  docker compose -p scc-test -f "$top/compose.yaml" -f "$top/compose.test.yaml" "$@"
}
# Removes the test broker, its network and its data.
stop_broker() {
  compose down --volumes --remove-orphans >/dev/null 2>&1 ||
    echo "backend: could not remove the test broker. Remove it with: docker compose -p scc-test down --volumes" >&2
}
# The project name is fixed, so one Docker host runs one test broker at a time.
# A second run must not take the broker away from a run that is still going:
# it stops here and removes nothing. The same message appears after a run that
# was killed before it could clean up, and says how to remove what it left.
# This is a check, not a lock: two runs that start within the same second can
# both pass it, and then they disturb each other as two runs did before.
if ! existing=$(compose ps --all --quiet); then
  echo "backend: FAIL: docker compose could not look for a test broker. Check that Docker is running." >&2
  exit 1
fi
if [ -n "$existing" ]; then
  echo "backend: FAIL: a test broker exists already (compose project scc-test). Another make test or make check is running on this machine: wait for it. If none is, a killed run left it behind: docker compose -p scc-test down --volumes" >&2
  exit 1
fi
# From here on the broker is this run's own, so this run removes it when it
# exits. The trap is set only now: set earlier, it would remove the broker of
# the other run on the way out of the check above.
trap stop_broker EXIT
trap 'exit 130' INT TERM
# No container is left, but a killed run may have left the network or the data.
stop_broker
# --wait returns when the service's healthcheck passes, and fails when it does not.
if ! compose up --detach --wait rabbitmq; then
  compose logs --tail 20 rabbitmq >&2 || true
  echo "backend: FAIL: the RabbitMQ for the tests did not start or did not become healthy. Its last log lines are above. Check that Docker is running." >&2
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
  go test -race -count=1 ./...
' --network scc-test -e TEST_AMQP_URL=amqp://guest:guest@rabbitmq:5672/ || rc=$?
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
