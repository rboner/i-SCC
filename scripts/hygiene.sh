#!/bin/sh
# Repository checks that need no language toolchain.
# Each one guards a rule from CLAUDE.md. All failures are
# printed, then the script exits 1.
set -u

cd "$(git rev-parse --show-toplevel)" || exit 1
fail=0
bad() {
  echo "hygiene: FAIL: $1" >&2
  fail=1
}

# No secret file is tracked. .gitignore is the first guard, this is the second.
tracked=$(git ls-files -z | tr '\0' '\n' | grep -E '(^|/)\.env(\.[^/]*)?$|(^|/)secrets/|\.(pem|key)$' | grep -v -E '(^|/)\.env\.example$' || true)
[ -z "$tracked" ] || bad "secret files are tracked by git: $(echo "$tracked" | tr '\n' ' ')"

# Every .env.example lists names only, wherever it lies, in the working copy
# and as staged. Line numbers are printed, never the content.
with_values() { grep -n -v -E '^(#.*|[A-Za-z_][A-Za-z0-9_]*=)?$' | cut -d: -f1 | tr '\n' ' '; }
[ -f .env.example ] || bad ".env.example is missing"
# Names come NUL-separated, so git quotes nothing. Split on newlines only and
# without globbing, so a space in a folder name does not cut a path in two.
examples=$(git ls-files -z -co --exclude-standard | tr '\0' '\n' | grep -E '(^|/)\.env\.example$' || true)
old_ifs=$IFS
IFS='
'
set -f
for example in $examples; do
  values="$([ ! -f "$example" ] || with_values <"$example")$(git show ":$example" 2>/dev/null | with_values)"
  [ -z "$values" ] || bad "$example may hold only NAME= lines and comments. Check line(s): $values"
done
set +f
IFS=$old_ifs

# Whoever chooses a model in .env gets it: the two services that ask Claude are
# given every setting of the model that the code reads. Without that `make eval`
# measures another model than the one that was chosen, and is paid for.
settings=$(grep -o '"CLAUDE_[A-Z_]*"' backend/cmd/scc/api.go 2>/dev/null | tr -d '"')
[ -n "$settings" ] || bad "backend/cmd/scc/api.go reads no setting of the model"
for service in api eval; do
  given=$(sed -n "/^  $service:\$/,/^  [a-z]/p" compose.yaml 2>/dev/null)
  for name in $settings; do
    printf '%s\n' "$given" | grep -q -F "      $name: \${$name:-}" ||
      bad "the service $service in compose.yaml is not given $name, which backend/cmd/scc/api.go reads"
  done
done

# CLAUDE.md stays under 60 lines.
if [ -f CLAUDE.md ]; then
  lines=$(wc -l <CLAUDE.md | tr -d ' ')
  [ "$lines" -lt 60 ] || bad "CLAUDE.md has $lines lines, the limit is under 60"
else
  bad "CLAUDE.md is missing"
fi

# The image has the certificates of the authorities. Without them the first
# call to the Claude API fails, and nothing before it: no test runs the image.
grep -q '^COPY .*/etc/ssl/certs/ca-certificates\.crt /etc/ssl/certs/$' backend/Dockerfile 2>/dev/null ||
  bad "backend/Dockerfile copies no root certificates into the image, so it cannot call the Claude API"

# The API starts with the mock that reads its briefs. Without that,
# `docker compose up api` brings up an API that reads none, and no test starts
# the services.
sed -n '/^  api:$/,/^  [a-z]/p' compose.yaml 2>/dev/null | sed -n '/^    depends_on:$/,/^    [a-z]/p' | grep -q '^      llm-mock:$' ||
  bad "the service api in compose.yaml does not depend on llm-mock, so an API that is started alone reads no brief"

# Briefs that are kept apart are refused inside the repository. The script is
# run for it, with a docker that does nothing, so that a guard that is gone
# starts no stack.
stub=$(mktemp -d) || exit 1
printf '#!/bin/sh\nexit 0\n' >"$stub/docker" && chmod +x "$stub/docker"
if PATH="$stub:$PATH" APART=docs sh scripts/eval.sh eval-cases >/dev/null 2>&1; then
  bad "scripts/eval.sh takes a folder inside the repository as APART"
fi
if ! PATH="$stub:$PATH" APART="$stub" sh scripts/eval.sh eval-cases >/dev/null 2>&1; then
  bad "scripts/eval.sh refuses a folder outside of the repository as APART"
fi
rm -f "$stub/docker" && rmdir "$stub"

# The agent deny list still covers .env. Only the "deny" list is read, so an
# entry that moved to "allow" or "ask" does not count. This is a text search:
# it does not notice broken JSON, which Claude Code reports by itself when a
# session starts.
tr -d '\n' 2>/dev/null <.claude/settings.json |
  sed -n 's/.*"deny"[[:space:]]*:[[:space:]]*\[\([^]]*\)\].*/\1/p' |
  grep -q -F '"Read(.env)"' ||
  bad ".claude/settings.json no longer denies Read(.env)"

# Every agent in .claude/agents/ is a read-only reviewer that points to the one
# contract. Its frontmatter may set name, description and tools, nothing else.
# Claude Code also loads agents from subfolders, so there may be none.
[ -z "$(find .claude/agents -mindepth 1 -type d 2>/dev/null)" ] ||
  bad ".claude/agents/ has a subfolder. Agent files there would not be checked, so keep them at the top level"
for agent in .claude/agents/*.md; do
  front=$(awk 'NR==1 && $0=="---" {f=1; next} f && $0=="---" {exit} f' "$agent" 2>/dev/null)
  keys=$(printf '%s\n' "$front" | sed 's/:.*//' | tr '\n' ' ')
  if [ "$keys" != "name description tools " ] || ! printf '%s\n' "$front" | grep -q -x 'tools: Read, Grep, Glob'; then
    bad "$agent must set only name, description and 'tools: Read, Grep, Glob', so the reviewer stays read-only"
  fi
  grep -q -F 'docs/review-contract.md' "$agent" 2>/dev/null || bad "$agent does not point to docs/review-contract.md"
done

# The commit hook is installed. A clone does not install it by itself.
if [ -n "${CI:-}" ]; then
  echo "hygiene: hook check skipped in CI (CI runs make check itself)"
elif [ "$(git config --get core.hooksPath || true)" != ".githooks" ] || [ ! -x .githooks/pre-commit ]; then
  bad "the commit hook is not installed. Run: make hooks"
fi

# Every pinned tool has an entry in docs/dependencies.md with the same pin.
# A script that starts a container, or has an IMAGE= or GO_TOOL= line, names its
# images in lines IMAGE='...' or SOME_IMAGE='...', and a Go tool it downloads in
# a line GO_TOOL='...'.
# A pin that cannot be read is a failure, not a skipped check.
images=""
for script in $(grep -rlE '^([A-Z0-9_]*IMAGE|GO_TOOL)=|docker[ ]+(container[ ]+)?run' scripts --include='*.sh'); do
  image=$(sed -n "s/^[A-Z0-9_]*IMAGE='\(.*\)'$/\1/p" "$script")
  [ -n "$image" ] || bad "no image pin found in $script. Expected a line IMAGE='...'"
  # Every image line has to be readable, not only one of them.
  [ "$(grep -c -E '^[A-Z0-9_]*IMAGE=' "$script")" -eq "$(printf '%s\n' "$image" | grep -c .)" ] ||
    bad "no image pin found in one of the image lines of $script. Expected IMAGE='...'"
  tool=$(sed -n "s/^GO_TOOL='\(.*\)'$/\1/p" "$script")
  # A full version only: Go resolves @v1 or @v1.2 to the newest match, like @latest.
  if grep -q '^GO_TOOL=' "$script" &&
    ! printf '%s\n' "$tool" | grep -q -E '@v[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]+)?$'; then
    bad "no tool pin found in $script. Expected a line GO_TOOL='module/path@v1.2.3'"
  fi
  images="$images $image $tool"
done
[ -n "$images" ] || bad "no script with a pinned image was found in scripts/"
# In a workflow, an action (uses:) and a container image (container:, image:) are pins too.
# So is the image of a service in a compose file at the top of the repository.
actions=$(cat .github/workflows/*.yml .github/workflows/*.yaml \
  compose*.yaml compose*.yml docker-compose*.yaml docker-compose*.yml 2>/dev/null | sed -n \
  -e 's/^ *-* *uses: *\([^ ]*\).*$/\1/p' \
  -e 's/^ *container: *\([^ #]*\).*$/\1/p' \
  -e 's/^ *image: *\([^ #]*\).*$/\1/p')
# So is the base image of a stage in a Dockerfile. "scratch" is no image, and
# a stage may start from a stage above it, by that stage's name. Each file is
# read line by line, because Docker accepts more than one spelling: "from" in
# any case, options before the image, and a stage named like its own image.
bases=""
for dockerfile in $(git ls-files -co --exclude-standard | grep -E '(^|/)Dockerfile[^/]*$' || true); do
  stages=" scratch "
  # A last line without a newline at its end: read fills the words and still
  # reports the end of the file, so the line is taken when a word is there.
  while read -r word rest || [ -n "$word" ]; do
    case $word in
      [Ff][Rr][Oo][Mm]) ;;
      *) continue ;;
    esac
    # The words of the line, one by one, without expanding a * in them.
    set -f
    # shellcheck disable=SC2086
    set -- $rest
    set +f
    while [ $# -gt 0 ]; do
      case $1 in
        --*) shift ;;
        *) break ;;
      esac
    done
    if [ $# -eq 0 ]; then
      bad "a FROM line in $dockerfile names no image"
      continue
    fi
    case $stages in
      *" $1 "*) ;;
      *) bases="$bases $1" ;;
    esac
    # The name after AS counts as a stage only for the lines below this one.
    case ${2:-} in
      [Aa][Ss]) stages="$stages${3:-} " ;;
    esac
  done <"$dockerfile"
done
# Only the Pin column counts. The other columns name images in their text,
# such as `node` or `golang`, and that must not stand in for a pin.
documented=$(awk -F'|' 'NF > 4 { print $3 }' docs/dependencies.md 2>/dev/null)
for pin in $images $actions $bases; do
  printf '%s\n' "$documented" | grep -q -F "\`$pin\`" ||
    bad "$pin is used but has no entry with that exact pin in docs/dependencies.md"
done

[ "$fail" -eq 0 ] || exit 1
echo "hygiene: ok"
