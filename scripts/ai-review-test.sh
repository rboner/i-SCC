#!/usr/bin/env bash
# Tries scripts/ai-review.sh without the network. curl and gh are stand-ins:
# they answer from files and keep what they were sent. git and jq are the real
# ones. scripts/check-ai-review.sh runs this in a container, for `make check`.
set -euo pipefail

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export FAKE="$tmp/fake"

mkdir -p "$tmp/bin"
cat > "$tmp/bin/curl" <<'STANDIN'
#!/usr/bin/env bash
# Stand-in for curl: answers by the address it is called with.
out="" data="" url="" headers=""
args=("$@")
for ((i = 0; i < ${#args[@]}; i++)); do
  case "${args[$i]}" in
    -o) out="${args[$((i + 1))]}"; i=$((i + 1)) ;;
    --data) data="${args[$((i + 1))]}"; i=$((i + 1)) ;;
    -H) headers="$headers${args[$((i + 1))]}"$'\n'; i=$((i + 1)) ;;
    -w | --max-time) i=$((i + 1)) ;;
    http*) url="${args[$i]}" ;;
  esac
done
case "$url" in
  */v1/oauth/token)
    cat > "$FAKE/exchange.json"
    cat "$FAKE/exchange-reply.json"
    ;;
  */v1/messages)
    cp "${data#@}" "$FAKE/request.json"
    printf '%s' "$headers" > "$FAKE/headers"
    cat "$FAKE/reply.json" > "$out"
    cat "$FAKE/status"
    ;;
  *)
    printf '%s\n' "$url" > "$FAKE/identity-url"
    echo '{"value": "JWT-TEST"}'
    ;;
esac
STANDIN
cat > "$tmp/bin/gh" <<'STANDIN'
#!/usr/bin/env bash
# Stand-in for gh: keeps the comment it is asked to post.
if [ "${1:-} ${2:-}" != "pr comment" ]; then
  echo "unexpected call of gh: $*" >&2
  exit 1
fi
printf '%s\n' "$*" > "$FAKE/gh-arguments"
args=("$@")
for ((i = 0; i < ${#args[@]}; i++)); do
  if [ "${args[$i]}" = "--body-file" ]; then cp "${args[$((i + 1))]}" "$FAKE/comment.md"; fi
done
STANDIN
chmod +x "$tmp/bin/curl" "$tmp/bin/gh"

# A repository in the shape of a pull request whose base has moved on: the
# change adds first.go and second.go, the base got base-moved.go after the
# branch left it, and the checkout stands on a commit after the head, as the
# merge that GitHub checks out does. The reviewer has to see the two files of
# the change and neither of the others.
repo="$tmp/repo"
mkdir -p "$repo/docs"
cp "$root/docs/review-contract.md" "$repo/docs/"
git -C "$repo" init -q
commit() { git -C "$repo" add -A && git -C "$repo" -c user.name=test -c user.email=test@example.invalid commit -q -m "$1"; }
commit "where the branch leaves the base"
trunk=$(git -C "$repo" symbolic-ref --short HEAD)
git -C "$repo" checkout -q -b change
printf 'package first\n' > "$repo/first.go"
printf 'package second\n' > "$repo/second.go"
commit "the change"
head=$(git -C "$repo" rev-parse HEAD)
git -C "$repo" checkout -q "$trunk"
printf 'package moved\n' > "$repo/base-moved.go"
commit "the base moves on"
base=$(git -C "$repo" rev-parse HEAD)
git -C "$repo" checkout -q change
printf 'package after\n' > "$repo/after-head.go"
commit "after the head"

usage='"usage": {"input_tokens": 1200, "output_tokens": 340}'
normal='{"model": "claude-opus-5-6", "content": [{"type": "thinking", "thinking": "", "signature": "x"}, {"type": "text", "text": "Verdict: does what was asked\n\nFindings:\nNo findings."}], "stop_reason": "end_turn", '$usage'}'
exchange='{"access_token": "ACCESS-TEST"}'
cases=0

# run <name> <status of the Messages API> <its reply> [VARIABLE=value ...]
run() {
  case_name=$1
  local status=$2 reply=$3
  shift 3
  if [ -e "$FAKE" ]; then rm -r -- "$FAKE"; fi
  mkdir -p "$FAKE/tmp"
  printf '%s' "$status" > "$FAKE/status"
  printf '%s\n' "$reply" > "$FAKE/reply.json"
  printf '%s\n' "$exchange" > "$FAKE/exchange-reply.json"
  code=0
  (cd "$repo" && env PATH="$tmp/bin:$PATH" \
    GH_TOKEN=gh-test REPOSITORY=owner/repo PR_NUMBER=7 \
    PR_TITLE='A title with "quotes"' PR_BODY='A body with $dollar.' \
    BASE_SHA="$base" HEAD_SHA="$head" \
    FEDERATION_RULE_ID=fdrl_test ORGANIZATION_ID=org-test \
    SERVICE_ACCOUNT_ID=svac_test WORKSPACE_ID=wrkspc_test \
    ACTIONS_ID_TOKEN_REQUEST_URL='https://identity.test/token?x=1' \
    ACTIONS_ID_TOKEN_REQUEST_TOKEN=request-test \
    MODEL=claude-test DIFF_LIMIT=600000 TMPDIR="$FAKE/tmp" "$@" \
    bash "$root/scripts/ai-review.sh") > "$FAKE/printed" 2>&1 || code=$?
  cases=$((cases + 1))
  # Whatever the outcome, the script leaves nothing in the temporary folder.
  [ -z "$(ls -A "$FAKE/tmp")" ] || fail "left files behind: $(ls -A "$FAKE/tmp" | tr '\n' ' ')"
}

fail() {
  echo "ai-review: FAILED in the case \"$case_name\": $*" >&2
  echo "--- what the script printed:" >&2
  cat "$FAKE/printed" >&2
  exit 1
}
want_code() { [ "$code" -eq "$1" ] || fail "exit code $code, expected $1"; }
want_failure() { [ "$code" -ne 0 ] || fail "exit code 0, expected a failure"; }
want_printed() { grep -q -F -- "$1" "$FAKE/printed" || fail "did not print: $1"; }
want_comment() {
  [ -f "$FAKE/comment.md" ] || fail "posted no comment"
  grep -q -F -- "$1" "$FAKE/comment.md" || fail "the comment lacks: $1"
}
want_comment_without() { ! grep -q -F -- "$1" "$FAKE/comment.md" || fail "the comment has: $1"; }
want_no_comment() { [ ! -e "$FAKE/comment.md" ] || fail "posted a comment"; }
want_request() { jq -e "$1" "$FAKE/request.json" > /dev/null || fail "the request is not as expected: $1"; }
want_no_request() { [ ! -e "$FAKE/request.json" ] || fail "sent a request to the Messages API"; }

run "a normal reply" 200 "$normal"
want_code 0
want_comment "No findings."
want_comment 'AI review by `claude-opus-5-6`'
want_comment_without "The diff has"
want_comment_without "stopped early"
grep -q -F "pr comment 7 --repo owner/repo" "$FAKE/gh-arguments" || fail "the comment went to the wrong place"
grep -q -F "audience=https://api.anthropic.com" "$FAKE/identity-url" || fail "the identity token was asked for without the audience"
jq -e '.grant_type == "urn:ietf:params:oauth:grant-type:jwt-bearer" and .assertion == "JWT-TEST"
  and .federation_rule_id == "fdrl_test" and .organization_id == "org-test"
  and .service_account_id == "svac_test" and .workspace_id == "wrkspc_test"' \
  "$FAKE/exchange.json" > /dev/null || fail "the exchange was not asked for as expected"
grep -q -F "authorization: Bearer ACCESS-TEST" "$FAKE/headers" || fail "the request did not carry the access token"
grep -q -x -F "anthropic-version: 2023-06-01" "$FAKE/headers" || fail "the request did not name the version of the API"
grep -q -x -F "anthropic-beta: server-side-fallback-2026-07-01" "$FAKE/headers" || fail "the request did not ask for the beta that \"fallbacks\" needs"
want_printed "::add-mask::JWT-TEST"
want_printed "::add-mask::ACCESS-TEST"
want_request '.model == "claude-test" and .max_tokens == 40000 and .fallbacks == "default" and .output_config.effort == "high"'
want_request '.system | contains("material under review")'
want_request '.messages[0].content | contains("<review_contract>") and contains("A title with \"quotes\"")
  and contains("A body with $dollar.") and contains("first.go") and contains("second.go")'
want_request '.messages[0].content | (contains("base-moved.go") or contains("after-head.go")) | not'

run "an error of the API" 400 '{"type": "error", "error": {"type": "invalid_request_error", "message": "no such field"}}'
want_code 1
want_printed "The Claude API answered 400"
want_printed "invalid_request_error: no such field"
want_no_comment

run "a refusal" 200 '{"model": "claude-opus-5-6", "content": [], "stop_reason": "refusal", "stop_details": {"category": "test"}, '"$usage"'}'
want_code 1
want_printed "declined to review"
want_no_comment

run "a diff over the limit" 200 "$normal" DIFF_LIMIT=60
want_code 0
want_comment "The reviewer saw the first 60."
want_request '.messages[0].content | contains("The diff has") and contains("first.go") and (contains("second.go") | not)'

run "a reply that stopped early" 200 '{"model": "claude-opus-5-6", "content": [{"type": "text", "text": "Verdict: partly"}], "stop_reason": "max_tokens", '"$usage"'}'
want_code 0
want_comment "Verdict: partly"
want_comment 'The reply stopped early (`max_tokens`)'

run "a reply without text" 200 '{"model": "claude-opus-5-6", "content": [{"type": "thinking", "thinking": "", "signature": "x"}], "stop_reason": "end_turn", '"$usage"'}'
want_code 1
want_printed "The reply has no text."
want_no_comment

exchange='{"type": "error", "error": {"type": "permission_error", "message": "the rule does not match"}}'
run "a refused exchange" 200 "$normal"
exchange='{"access_token": "ACCESS-TEST"}'
want_failure
want_printed "the rule does not match"
want_no_request
want_no_comment

run "a variable that is not set" 200 "$normal" WORKSPACE_ID=
want_code 1
want_printed "WORKSPACE_ID is not set."
want_no_request
want_no_comment

run "no token for the comment" 200 "$normal" GH_TOKEN=
want_code 1
want_printed "GH_TOKEN is not set."
want_no_request
want_no_comment

echo "ai-review: ok ($cases cases, with stand-ins for curl and gh)"
