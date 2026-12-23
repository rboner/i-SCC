# One entry point for every deterministic check.
#
#   make check      everything, including the tests of the check scripts themselves.
#                   Run it before calling a change done. CI runs the same.
#   make precommit  what the commit hook runs: hygiene and a secret scan of the
#                   staged changes. It skips the script tests, the history scan and
#                   the area checks, so a commit stays fast once test suites exist.
#   make hooks      install the commit hook. Needed once per clone.
#   make audit      known vulnerabilities in the Go modules of backend/. Not part
#                   of `make check`: it needs the network, and its result changes
#                   when the vulnerability database does.
#
# Written for GNU Make 3.81: no .ONESHELL, no $(file ...), no grouped targets.

SHELL := /bin/sh

# No check sees a real API key. Tests use the fake model client.
unexport ANTHROPIC_API_KEY

# One target per product area. backend is Go, frontend is an npm project.
AREAS := backend frontend

.PHONY: check precommit hooks audit hygiene selftest secrets-staged secrets-history $(AREAS)

check: precommit selftest secrets-history $(AREAS)
	@missing=""; for a in $(AREAS); do [ -d "$$a" ] || missing="$$missing $$a"; done; \
	if [ -n "$$missing" ]; then echo "check: PASSED, but nothing was checked for:$$missing"; \
	else echo "check: PASSED"; fi

precommit: hygiene secrets-staged

hooks:
	git config core.hooksPath .githooks
	@echo "hooks: installed (core.hooksPath=.githooks)"

hygiene:
	@sh scripts/hygiene.sh

selftest:
	@sh scripts/selftest.sh

secrets-staged:
	@sh scripts/secret-scan.sh staged

secrets-history:
	@sh scripts/secret-scan.sh history

# backend/ is a Go module: gofmt, go vet and the tests with the race detector,
# from a pinned Docker image. The script says so when backend/ does not exist.
backend:
	@sh scripts/check-backend.sh

audit:
	@sh scripts/check-backend.sh audit

# frontend/ is an npm project: npm ci, then its own format:check, lint,
# typecheck and test scripts, from a pinned Node image. The script says so when
# frontend/ does not exist.
frontend:
	@sh scripts/check-frontend.sh
