#!/bin/sh
# Tests for scripts/hygiene.sh, scripts/secret-scan.sh and scripts/check-backend.sh.
# Run by `make check`.
# Each case breaks one thing in a temporary copy of the repository and expects
# the check to fail with a given message. A case that passes instead means a
# guard is broken.
set -u

src=$(git rev-parse --show-toplevel) || exit 1
unset GIT_DIR GIT_INDEX_FILE GIT_WORK_TREE
tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT
repo=$tmp/repo
fail=0

# A fresh copy of the working tree: tracked and untracked files, nothing ignored,
# and without the product folders. These tests are about the check scripts, and
# the backend cases below need to start with no backend/ at all.
fresh() {
  rm -rf "$repo" && mkdir "$repo"
  (cd "$src" && git ls-files -z -co --exclude-standard -- . ':(exclude)backend' ':(exclude)frontend' | tar --null -T - -cf - 2>/dev/null) | (cd "$repo" && tar -xf -)
  cd "$repo" || exit 1
  git init -q .
  git config user.name selftest
  git config user.email selftest@example.invalid
  git config core.hooksPath .githooks
  git add -A
}

# must_pass <command...>: the command has to exit 0.
must_pass() {
  if ! "$@" >"$tmp/out" 2>&1; then
    echo "selftest: FAIL: had to pass but failed: $*" >&2
    sed 's/^/    /' "$tmp/out" >&2
    fail=1
  fi
}

# must_fail <text> <command...>: the command has to exit non-zero and print <text>.
must_fail() {
  text=$1
  shift
  if "$@" >"$tmp/out" 2>&1; then
    echo "selftest: FAIL: had to fail with '$text' but passed: $*" >&2
    fail=1
  elif ! grep -q -e "$text" "$tmp/out"; then
    echo "selftest: FAIL: failed, but not with '$text': $*" >&2
    sed 's/^/    /' "$tmp/out" >&2
    fail=1
  fi
}

# Replace one file with the output of a filter: edit <file> <command...>
edit() {
  file=$1
  shift
  "$@" <"$file" >"$tmp/edit" && cp "$tmp/edit" "$file"
}

hygiene() { env -u CI sh scripts/hygiene.sh; }

# --- hygiene.sh ---

fresh
must_pass hygiene

fresh
echo 'DB_PASSWORD=value' >>.env.example
must_fail 'only NAME= lines' hygiene

fresh
cp .env.example "$tmp/keep"
echo 'DB_PASSWORD=value' >>.env.example
git add .env.example
cp "$tmp/keep" .env.example
must_fail 'only NAME= lines' hygiene

fresh
echo dummy >.env
git add -f .env
must_fail 'secret files are tracked' hygiene

fresh
echo dummy >'clé.pem'
git add -f 'clé.pem'
must_fail 'secret files are tracked' hygiene

fresh
i=0
while [ "$i" -lt 60 ]; do
  echo "- filler" >>CLAUDE.md
  i=$((i + 1))
done
must_fail 'CLAUDE.md has' hygiene

fresh
edit .claude/settings.json grep -v '"Read(.env)"'
must_fail 'no longer denies' hygiene

fresh
git config --unset core.hooksPath
must_fail 'hook is not installed' hygiene

fresh
edit .claude/agents/reviewer.md sed 's/^tools: Read, Grep, Glob$/tools: Read, Grep, Glob, Bash/'
must_fail 'stays read-only' hygiene

fresh
edit .claude/agents/go-reviewer.md sed 's/^tools: Read, Grep, Glob$/tools: Read, Grep, Glob\
permissionMode: bypassPermissions/'
must_fail 'stays read-only' hygiene

fresh
edit .claude/agents/go-reviewer.md sed 's/review-contract/some-other-file/g'
must_fail 'does not point to docs/review-contract.md' hygiene

fresh
rm .claude/agents/reviewer.md .claude/agents/go-reviewer.md
must_fail 'stays read-only' hygiene

# Claude Code also loads agents from subfolders.
fresh
mkdir .claude/agents/extra
printf '%s\n' '---' 'name: extra' 'description: x' 'tools: Read, Bash' '---' 'See docs/review-contract.md' >.claude/agents/extra/extra.md
must_fail 'subfolder' hygiene

fresh
edit docs/dependencies.md grep -v 'ghcr.io/gitleaks'
must_fail 'has no entry' hygiene

fresh
edit scripts/secret-scan.sh sed "s/^\(IMAGE='[^@]*\)@.*'$/\1'/"
must_fail 'has no entry' hygiene

fresh
edit scripts/secret-scan.sh sed 's/^IMAGE=.*$/IMAGE="example.invalid\/tool:v1"/'
must_fail 'no image pin' hygiene

fresh
edit scripts/check-backend.sh sed 's/^IMAGE=.*$/IMAGE="example.invalid\/tool:v1"/'
must_fail 'no image pin' hygiene

fresh
edit docs/dependencies.md grep -v 'golang:'
must_fail 'has no entry' hygiene

fresh
edit docs/dependencies.md grep -v 'govulncheck@'
must_fail 'has no entry' hygiene

fresh
edit scripts/check-backend.sh sed 's/^GO_TOOL=.*$/GO_TOOL="example.invalid\/tool@v1.0.0"/'
must_fail 'no tool pin' hygiene

fresh
edit scripts/check-backend.sh sed "s/^GO_TOOL='\\(.*\\)@v.*'$/GO_TOOL='\\1@latest'/"
must_fail 'no tool pin' hygiene

# A version prefix floats like @latest. Changed in both files, so only the pin check can object.
fresh
edit scripts/check-backend.sh sed 's/govulncheck@v[0-9.]*/govulncheck@v1/'
edit docs/dependencies.md sed 's/govulncheck@v[0-9.]*/govulncheck@v1/'
must_fail 'no tool pin' hygiene

# No script starts a container any more: that must not count as "all pins recorded".
fresh
edit scripts/secret-scan.sh sed 's/docker \(run\)/docker-\1/; s/^IMAGE=/image=/'
edit scripts/check-backend.sh sed 's/docker \(run\)/docker-\1/; s/^IMAGE=/image=/; s/^GO_TOOL=/go_tool=/'
must_fail 'no script with a pinned image' hygiene

fresh
edit .github/workflows/check.yml sed 's/\(uses: [^@]*@\)[0-9a-f]*/\10000000/'
must_fail 'has no entry' hygiene

# --- secret-scan.sh with a stub `docker` ---

mkdir "$tmp/stub"
cat >"$tmp/stub/docker" <<'STUB'
#!/bin/sh
# Prints $STUB_OUT, exits $STUB_RC, and keeps the arguments it was called with.
printf '%s\n' "$*" >"$(dirname "$0")/args"
printf '%s\n' "$STUB_OUT"
exit "$STUB_RC"
STUB
chmod +x "$tmp/stub/docker"
scan_stub() { STUB_OUT=$1 STUB_RC=$2 PATH="$tmp/stub:$PATH" sh scripts/secret-scan.sh "$3"; }

fresh
must_pass scan_stub 'INF no leaks found' 0 staged
must_fail 'possible secret found' scan_stub 'WRN leaks found: 1' 3 staged
must_fail 'reported an error' scan_stub '12:00AM ERR error="stderr is not empty"' 0 staged
must_fail 'did not run' scan_stub 'Cannot connect to the Docker daemon' 1 staged

# History on an unborn branch: other refs have commits, so the scanner must be called.
git commit -q --no-verify -m base
git checkout -q --orphan unborn
must_fail 'reported an error' scan_stub '12:00AM ERR stub was called' 0 history

# --- secret-scan.sh with the real scanner ---

# A random string in the shape of a key. It was never issued.
fake_key() { printf 'ghp_%s' "$(LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c 36)"; }

fresh
must_pass sh scripts/secret-scan.sh staged

# An inline allow comment must not hide a key.
printf 'token: %s # gitleaks:allow\n' "$(fake_key)" >leak.txt
git add leak.txt
must_fail 'possible secret found' sh scripts/secret-scan.sh staged
git rm -q --cached leak.txt

# Git inside the container cannot read this index. The scanner then exits 0.
printf 'not an index\n' >.git/broken-index
must_fail 'reported an error' env GIT_INDEX_FILE="$repo/.git/broken-index" sh scripts/secret-scan.sh staged

# --- check-backend.sh ---

# The Go fixture as backend/ in a fresh copy.
backend_fixture() {
  fresh
  mkdir backend
  cp scripts/testdata/gomod/* backend/
}

fresh
must_pass sh -c 'sh scripts/check-backend.sh | grep -q "backend/ does not exist"'

fresh
mkdir backend
must_fail 'no go.mod' sh scripts/check-backend.sh

backend_fixture
mkdir backend/tools
printf 'module example.invalid/tools\n\ngo 1.27\n' >backend/tools/go.mod
must_fail 'second go.mod' sh scripts/check-backend.sh

backend_fixture
must_fail 'the Go checks failed' env STUB_OUT='Cannot connect to the Docker daemon' STUB_RC=1 PATH="$tmp/stub:$PATH" sh scripts/check-backend.sh

# The audit: its exit code decides, whatever the scanner printed.
fresh
must_pass sh -c 'sh scripts/check-backend.sh audit | grep -q "backend/ does not exist"'

backend_fixture
must_pass env STUB_OUT='No vulnerabilities found.' STUB_RC=0 PATH="$tmp/stub:$PATH" sh scripts/check-backend.sh audit
# The stub cannot tell whether the scanner ran, so check what it was asked to run.
tool=$(sed -n "s/^GO_TOOL='\\(.*\\)'$/\\1/p" scripts/check-backend.sh)
must_pass grep -q -F "go run $tool ./..." "$tmp/stub/args"
must_fail 'audit: FAIL' env STUB_OUT='Vulnerability #1: GO-0000-0000' STUB_RC=3 PATH="$tmp/stub:$PATH" sh scripts/check-backend.sh audit

fresh
mkdir backend
must_fail 'no go.mod' sh scripts/check-backend.sh audit

# The rest runs the real Go toolchain.
# A second run must run the tests again, not replay a stored result.
backend_fixture
must_pass sh -c 'sh scripts/check-backend.sh && ! sh scripts/check-backend.sh | grep -q "(cached)"'

# A test file is not a test. Two ways to have one and still test nothing.
backend_fixture
echo 'package notes' >backend/notes_test.go
must_fail 'found no test' sh scripts/check-backend.sh

backend_fixture
{
  printf '//go:build integration\n\n'
  cat scripts/testdata/gomod/notes_test.go
} >backend/notes_test.go
must_fail 'found no test' sh scripts/check-backend.sh

backend_fixture
printf 'package notes\n\nfunc   Unformatted( ) int {\nreturn 1\n}\n' >backend/unformatted.go
must_fail 'not formatted' sh scripts/check-backend.sh

# go test runs some vet checks by itself, a self-assignment is not one of them.
# So this case fails only while go vet is part of the script.
backend_fixture
cat >backend/vet.go <<'GO'
package notes

func keep(n int) int {
	n = n
	return n
}
GO
must_fail 'self-assignment' sh scripts/check-backend.sh

# This test asserts nothing. Only the race detector makes it fail.
backend_fixture
cat >backend/race_test.go <<'GO'
package notes

import (
	"sync"
	"testing"
)

func TestSharedCounter(t *testing.T) {
	var wg sync.WaitGroup
	n := 0
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n++
		}()
	}
	wg.Wait()
	_ = n
}
GO
must_fail 'DATA RACE' sh scripts/check-backend.sh

# End to end through the commit hook: `git commit -a`, from a symlinked path.
fresh
git commit -q --no-verify -m base
ln -s "$repo" "$tmp/link" && cd "$tmp/link" || exit 1
printf 'token: %s\n' "$(fake_key)" >>README.md
must_fail 'possible secret found' git commit -q -a -m leak

[ "$fail" -eq 0 ] || exit 1
echo "selftest: ok"
