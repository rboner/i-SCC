#!/bin/sh
# Checks for frontend/: format, lint, type check and tests.
#
# The tools belong to the frontend: they are in its package.json, pinned by its
# package-lock.json. This script only runs them, from a pinned Node image, so
# neither Node nor the tools have to be installed on the host:
#   npm ci, then the npm scripts format:check, lint, typecheck and test.
# The npm download cache lives in the Docker volume harness-npm-cache.
# scripts/selftest.sh has the cases for this script.
set -eu

IMAGE='node:22.24.0-slim@sha256:c88745c2d38bc82ba20d2bdfdb18423b1d2b8968dbcfc6dbae140044ed14b31e'
STEPS='format:check lint typecheck test'

top=$(cd "$(git rev-parse --show-toplevel)" && pwd -P)
dir=$top/frontend

if [ ! -d "$dir" ]; then
  echo "frontend: no checks yet (frontend/ does not exist)"
  exit 0
fi
if [ ! -f "$dir/package.json" ]; then
  echo "frontend: FAIL: frontend/ exists but has no package.json, so there is nothing to run." >&2
  exit 1
fi
# Without the lockfile npm ci cannot install, and versions would float.
if [ ! -f "$dir/package-lock.json" ]; then
  echo "frontend: FAIL: frontend/ has no package-lock.json. Commit the lockfile." >&2
  exit 1
fi
# A step that is not defined would be skipped, so each one has to exist.
for step in $STEPS; do
  if ! jq -e --arg s "$step" '.scripts[$s] // empty | length > 0' "$dir/package.json" >/dev/null 2>&1; then
    echo "frontend: FAIL: frontend/package.json has no \"$step\" script. It needs: $STEPS." >&2
    exit 1
  fi
done

# The source is mounted read-only and copied inside the container, because
# npm ci writes node_modules next to package.json. A node_modules folder on
# the host is left out: it may hold binaries for another system.
rc=0
docker run --rm \
  -v "$dir:/src:ro" -v harness-npm-cache:/root/.npm \
  "$IMAGE" sh -c '
    mkdir /work && cd /src && tar -cf - --exclude=./node_modules . | tar -xf - -C /work && cd /work || exit 1
    npm ci --no-audit --no-fund || exit 1
    for step in '"$STEPS"'; do
      echo "frontend: npm run $step"
      npm run --silent "$step" || exit 1
    done
  ' || rc=$?
if [ "$rc" -ne 0 ]; then
  echo "frontend: FAIL: a frontend check failed (exit $rc). The last \"npm run\" line above says which. If there is none, check that Docker is running." >&2
  exit 1
fi
echo "frontend: ok ($STEPS)"
