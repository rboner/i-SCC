#!/bin/sh
# Secret scan: one pinned scanner, one configuration (.gitleaks.toml).
#
#   secret-scan.sh staged    what is about to be committed (commit hook)
#   secret-scan.sh history   every commit on every ref (make check, CI)
#
# The scanner runs from a pinned Docker image, read-only and without network,
# so nothing is installed on the host. If it cannot run, this script fails.
# It never reports a pass for a scan that did not happen.
# scripts/selftest.sh tests every failing path below.
set -eu

IMAGE='ghcr.io/gitleaks/gitleaks:v8.30.1@sha256:c00b6bd0aeb3071cbcb79009cb16a60dd9e0a7c60e2be9ab65d25e6bc8abbb7f'
LEAK=3 # exit code we ask the scanner to use for findings; 1 stays "scanner error"

mode=${1:-}
top=$(cd "$(git rev-parse --show-toplevel)" && pwd -P)
cd "$top"
# In a worktree the git data lives outside $top, so it is mounted as well.
gitdir=$(cd "$(git rev-parse --git-common-dir)" && pwd -P)

# `git commit -a` and `git commit <path>` give the hook a temporary index, as a
# path that may go through a symlink. The container gets the physical path, and
# the path has to be inside a mount: git treats a missing index as an empty one.
index=${GIT_INDEX_FILE:-$(git rev-parse --git-path index)}
index=$(cd "$(dirname "$index")" && pwd -P)/$(basename "$index")
case $index in
  "$top"/* | "$gitdir"/*) ;;
  *)
    echo "secrets: FAIL ($mode): the index $index is outside the repository, so the scanner cannot read it." >&2
    exit 1
    ;;
esac

scan() {
  rc=0
  # Same absolute paths inside the container, so worktree pointers resolve.
  # Inline "gitleaks:allow" comments are ignored: exceptions go in .gitleaks.toml.
  out=$(docker run --rm --network none \
    -v "$top:$top:ro" -v "$gitdir:$gitdir:ro" -w "$top" \
    -e "GIT_INDEX_FILE=$index" \
    "$IMAGE" git "$@" \
    --config "$top/.gitleaks.toml" --exit-code "$LEAK" --ignore-gitleaks-allow \
    --no-banner --no-color --redact --verbose 2>&1) || rc=$?
  printf '%s\n' "$out"
  if [ "$rc" -eq "$LEAK" ]; then
    echo "secrets: FAIL ($mode): possible secret found. Values are redacted above." >&2
    exit 1
  fi
  if [ "$rc" -ne 0 ]; then
    echo "secrets: FAIL ($mode): the scanner did not run (exit $rc). Is Docker running?" >&2
    exit 1
  fi
  # The scanner exits 0 and prints "no leaks found" when git inside the
  # container cannot read the repository. Its ERR line is the only sign.
  if printf '%s\n' "$out" | grep -q ' ERR '; then
    echo "secrets: FAIL ($mode): the scanner reported an error above, so nothing counts as scanned." >&2
    exit 1
  fi
}

case $mode in
  staged)
    scan --pre-commit --staged
    ;;
  history)
    # Any commit on any ref counts, also when the current branch has none yet.
    if [ -n "$(git rev-list -n 1 --all)" ]; then
      scan
    else
      echo "secrets: no ref has a commit yet, so there is no history to scan"
      exit 0
    fi
    ;;
  *)
    echo "usage: secret-scan.sh staged|history" >&2
    exit 2
    ;;
esac

echo "secrets: ok ($mode)"
