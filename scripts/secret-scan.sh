#!/bin/sh
# Secret scan: one pinned scanner, one configuration (.gitleaks.toml).
#
#   secret-scan.sh staged    what is about to be committed (commit hook)
#   secret-scan.sh history   every commit on every ref, merges included (make check, CI)
#
# The scanner runs from a pinned Docker image, read-only and without network,
# so nothing is installed on the host. If it cannot run, or reads nothing
# although there was something to read, this script fails.
# The scanner reads what git prints as a diff. docs/harness.md, "Limits", lists what
# that leaves out.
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

# An ignore file would silence findings by fingerprint, outside .gitleaks.toml.
if [ -e "$top/.gitleaksignore" ]; then
  echo "secrets: FAIL ($mode): .gitleaksignore exists. An exception goes in .gitleaks.toml, with an entry in docs/decision-log.md." >&2
  exit 1
fi

# scan <how many things there are to read> <what the scanner prints when it read nothing> <scanner options...>
scan() {
  expect=$1
  nothing=$2
  shift 2
  rc=0
  # Same absolute paths inside the container, so worktree pointers resolve.
  # Inline "gitleaks:allow" comments are ignored: exceptions go in .gitleaks.toml.
  # Colours are switched off for git in the container: with color.ui=always in
  # the repository's config the scanner cannot parse the diff and reads nothing.
  out=$(docker run --rm --network none \
    -v "$top:$top:ro" -v "$gitdir:$gitdir:ro" -w "$top" \
    -e "GIT_INDEX_FILE=$index" \
    -e GIT_CONFIG_COUNT=2 \
    -e GIT_CONFIG_KEY_0=color.ui -e GIT_CONFIG_VALUE_0=false \
    -e GIT_CONFIG_KEY_1=color.diff -e GIT_CONFIG_VALUE_1=false \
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
  # Last guard, for whatever else makes the diff unreadable to the scanner.
  if [ "$expect" -gt 0 ] && printf '%s\n' "$out" | grep -q -F "$nothing"; then
    echo "secrets: FAIL ($mode): the scanner read nothing although there was something to scan." >&2
    exit 1
  fi
}

case $mode in
  staged)
    # Lines the staged change adds. Binary files count as none.
    added=$(git diff --cached --numstat | awk '$1 ~ /^[0-9]+$/ { n += $1 } END { print n + 0 }')
    scan "$added" 'scanned ~0 bytes' --pre-commit --staged
    ;;
  history)
    # Any commit on any ref counts, also when the current branch has none yet.
    # -m makes git print what a merge commit changed against each parent.
    # Without it a key that exists only in a merge is never shown to the scanner.
    if [ -n "$(git rev-list -n 1 --all)" ]; then
      scan 1 'INF 0 commits scanned' --log-opts="--full-history --all -m"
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
