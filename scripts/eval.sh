#!/bin/sh
# Measures the model with the briefs of backend/internal/eval, or only checks
# the briefs. `make eval` and `make eval-cases` call it; docs/eval.md has the
# rest.
#
#   sh scripts/eval.sh eval|eval-cases
#   APART: a folder with briefs that are kept out of the repository
set -eu

command=${1:-}
case "$command" in
  eval | eval-cases) ;;
  *) echo "usage: sh scripts/eval.sh eval|eval-cases" >&2; exit 2 ;;
esac

# CDPATH is emptied for each cd whose output is used: with it set, a relative
# cd may enter another folder and prints where it went.
top=$(CDPATH= cd "$(dirname "$0")/.." && pwd -P)
set --
if [ -n "${APART:-}" ]; then
  if ! apart=$(CDPATH= cd "$APART" 2>/dev/null && pwd -P); then
    echo "eval: FAIL: APART is $APART, and that is no folder." >&2
    exit 1
  fi
  # In here an agent that works on the prompt would read them, and so could
  # a commit.
  case "$apart/" in
    "$top"/*)
      echo "eval: FAIL: APART is $APART, and that is inside the repository. The briefs are kept out of it: see docs/eval.md." >&2
      exit 1
      ;;
  esac
  set -- --volume "$apart:/apart:ro" --env EVAL_APART=/apart
fi

cd "$top"
# Made here, so that it belongs to whoever runs this and not to root.
mkdir -p docs/eval
# As the user of this shell, who can write into that folder. The image has no
# user of its own that could.
exec docker compose run --rm --user "$(id -u):$(id -g)" "$@" eval "$command"
