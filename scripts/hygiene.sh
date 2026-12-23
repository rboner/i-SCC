#!/bin/sh
# Repository checks that need no language toolchain.
# Each one guards a rule from CLAUDE.md or the design. All failures are
# printed, then the script exits 1.
set -u

cd "$(git rev-parse --show-toplevel)" || exit 1
fail=0
bad() {
  echo "hygiene: FAIL: $1" >&2
  fail=1
}

# No secret file is tracked. .gitignore is the first guard, this is the second.
tracked=$(git -c core.quotePath=false ls-files | grep -E '(^|/)\.env(\.[^/]*)?$|(^|/)secrets/|\.(pem|key)$' | grep -v -E '(^|/)\.env\.example$' || true)
[ -z "$tracked" ] || bad "secret files are tracked by git: $(echo "$tracked" | tr '\n' ' ')"

# .env.example lists names only, in the working copy and as staged.
# Line numbers are printed, never the content.
with_values() { grep -n -v -E '^(#.*|[A-Za-z_][A-Za-z0-9_]*=)?$' | cut -d: -f1 | tr '\n' ' '; }
if [ -f .env.example ]; then
  values="$(with_values <.env.example)$(git show :.env.example 2>/dev/null | with_values)"
  [ -z "$values" ] || bad ".env.example may hold only NAME= lines and comments. Check line(s): $values"
else
  bad ".env.example is missing"
fi

# CLAUDE.md stays under 60 lines.
if [ -f CLAUDE.md ]; then
  lines=$(wc -l <CLAUDE.md | tr -d ' ')
  [ "$lines" -lt 60 ] || bad "CLAUDE.md has $lines lines, the limit is under 60"
else
  bad "CLAUDE.md is missing"
fi

# The agent deny list parses and still covers .env.
if ! command -v jq >/dev/null 2>&1; then
  bad "jq is not installed, so .claude/settings.json was not checked"
elif ! jq -e '.permissions.deny | index("Read(.env)")' .claude/settings.json >/dev/null 2>&1; then
  bad ".claude/settings.json is not valid JSON or no longer denies Read(.env)"
fi

# The commit hook is installed. A clone does not install it by itself.
if [ -n "${CI:-}" ]; then
  echo "hygiene: hook check skipped in CI (CI runs make check itself)"
elif [ "$(git config --get core.hooksPath || true)" != ".githooks" ] || [ ! -x .githooks/pre-commit ]; then
  bad "the commit hook is not installed. Run: make hooks"
fi

# Every pinned tool has an entry in docs/dependencies.md with the same pin.
# A pin that cannot be read is a failure, not a skipped check.
image=$(sed -n "s/^IMAGE='\(.*\)'$/\1/p" scripts/secret-scan.sh)
[ -n "$image" ] || bad "no image pin found in scripts/secret-scan.sh. Expected a line IMAGE='...'"
actions=$(cat .github/workflows/*.yml .github/workflows/*.yaml 2>/dev/null | sed -n 's/^ *-* *uses: *\([^ ]*\).*$/\1/p')
for pin in $image $actions; do
  grep -q -F "\`$pin\`" docs/dependencies.md 2>/dev/null ||
    bad "$pin is used but has no entry with that exact pin in docs/dependencies.md"
done

[ "$fail" -eq 0 ] || exit 1
echo "hygiene: ok"
