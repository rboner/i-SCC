#!/bin/sh
# Checks for frontend/: format, lint, type check and tests.
#
# The tools belong to the frontend: they are in its package.json, pinned by its
# package-lock.json. This script only runs them, from a pinned Node image, so
# neither Node nor the tools have to be installed on the host:
#   npm ci, then the npm scripts format:check, lint, typecheck and test.
# The npm download cache lives in the Docker volume harness-npm-cache.
set -eu

IMAGE='node:22.24.0-slim@sha256:c88745c2d38bc82ba20d2bdfdb18423b1d2b8968dbcfc6dbae140044ed14b31e'
STEPS='format:check lint typecheck test'

# The repository is the folder above this script, so `make test` needs no git.
# CDPATH is emptied for this one command: with it set, a relative cd may
# enter another folder and prints where it went, and $top would hold that.
top=$(CDPATH= cd "$(dirname "$0")/.." && pwd -P)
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
# The source is mounted read-only and copied inside the container, because
# npm ci writes node_modules next to package.json. A node_modules folder on
# the host is left out: it may hold binaries for another system.
rc=0
docker run --rm \
  -v "$dir:/src:ro" -v harness-npm-cache:/root/.npm \
  "$IMAGE" sh -c '
    mkdir /work && cd /src && tar -cf - --exclude=./node_modules . | tar -xf - -C /work && cd /work || exit 1
    # An empty script would run nothing and pass, so each of the four has to be defined.
    for step in '"$STEPS"'; do
      node -e "process.exit(require(\"./package.json\").scripts?.[process.argv[1]] ? 0 : 1)" "$step" || {
        echo "frontend: package.json has no \"$step\" script. It needs: '"$STEPS"'."
        exit 1
      }
    done
    npm ci --no-audit --no-fund || exit 1
    for step in '"$STEPS"'; do
      echo "frontend: npm run $step"
      npm run --silent "$step" || exit 1
    done
  ' || rc=$?
if [ "$rc" -ne 0 ]; then
  echo "frontend: FAIL: a frontend check failed (exit $rc). The last \"npm run\" line above says which step. If nothing above names a cause, check that Docker is running." >&2
  exit 1
fi
echo "frontend: ok ($STEPS)"
