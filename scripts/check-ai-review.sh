#!/bin/sh
# The check of the AI review script: runs scripts/ai-review-test.sh in a
# container that has bash, git and jq, so that `make check` needs none of them
# on the host. The repository is mounted read-only and the container has no
# network; the test uses stand-ins for curl and gh.
#
# The first run builds a small image from the pinned base below and needs the
# network for that. Docker keeps its layers, and a later run reuses them. A
# later run with the network off was not tried.
set -eu

IMAGE='alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e'
TAG=scc-ai-review-test

CDPATH= cd -- "$(dirname -- "$0")/.."

# The packages are not pinned: apk installs what this Alpine release offers on
# the day the image is built.
if ! docker build -q -t "$TAG" --build-arg BASE="$IMAGE" - > /dev/null <<'DOCKERFILE'
ARG BASE
FROM ${BASE}
RUN apk add --no-cache bash git jq
DOCKERFILE
then
  echo "ai-review: FAIL: could not build the image for the test. Is Docker running, and is the network up?" >&2
  exit 1
fi

docker run --rm --network none -v "$PWD":/src:ro -w /src "$TAG" bash scripts/ai-review-test.sh
