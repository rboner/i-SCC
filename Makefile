# One entry point for every deterministic check.
#
#   make check      everything, including the tests of the check scripts themselves.
#                   Run it before calling a change done. CI runs the same.
#   make precommit  what the commit hook runs: hygiene and a secret scan of the
#                   staged changes. It skips the script tests, the history scan and
#                   the area checks, so a commit stays fast once test suites exist.
#   make hooks      install the commit hook. Needed once per clone.
#
# Written for GNU Make 3.81: no .ONESHELL, no $(file ...), no grouped targets.

SHELL := /bin/sh

# No check sees a real API key. Tests use the fake model client.
unexport ANTHROPIC_API_KEY

# One target per product area. An area target is a stub until its folder exists.
AREAS := backend frontend

.PHONY: check precommit hooks hygiene selftest secrets-staged secrets-history $(AREAS)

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

# Area stubs. While an area has no folder, say that nothing is checked.
# Once the folder exists, fail until this recipe is replaced with the real
# format, lint, type check and test commands for that area.
$(AREAS):
	@if [ -d "$@" ]; then \
		echo "$@: FAIL: $@/ exists but 'make $@' runs no checks. Replace the stub in the Makefile." >&2; \
		exit 1; \
	else \
		echo "$@: no checks yet ($@/ does not exist)"; \
	fi
