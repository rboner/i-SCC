# One entry point for every deterministic check.
#
#   make test       the checks of backend/ and frontend/: format, lint, types
#                   and tests. Needs Docker and nothing else on the machine.
#   make check      everything: hygiene, the secret scan, the check of the AI
#                   review script and `make test`. Run it before calling a
#                   change done. CI runs the same.
#   make precommit  what the commit hook runs: hygiene and a secret scan of the
#                   staged changes. It skips the history scan and the area
#                   checks, so a commit stays fast once test suites exist.
#   make hooks      install the commit hook. Needed once per clone.
#   make audit      known vulnerabilities in the Go modules of backend/. Not part
#                   of `make check`: it needs the network, and its result changes
#                   when the vulnerability database does.
#   make eval       measure the model with the briefs of the eval. With
#                   LLM_MODE=real it asks Claude and costs money. APART is a
#                   folder with briefs that are kept out of the repository.
#   make eval-cases only check the briefs, those of APART too. Asks no model.
#   make outage     close the mock provider of the running stack for SECONDS;
#   make throttle   or make it answer 429 for SECONDS. CHANNEL is sms or
#                   email; without it both. SECONDS=0 ends it.
#   make dlq-redrive       put the dead messages of CAMPAIGN back in the queue
#   make republish-overdue ask again for the messages of CAMPAIGN that have been
#                          due for longer than OLDER_THAN seconds, 300 if not said
#   make reconcile         compare CAMPAIGN with what the provider wrote down,
#                          and fail when the two do not agree
#   make withdraw-consent  take back the consent for ADDRESS, a phone number or
#                          an e-mail address
#
# Written for GNU Make 3.81: no .ONESHELL, no $(file ...), no grouped targets.

SHELL := /bin/sh

# No check sees a real API key. Tests use the fake model client.
unexport ANTHROPIC_API_KEY

# One target per product area. backend is Go, frontend is an npm project.
AREAS := backend frontend

.PHONY: test check precommit hooks audit hygiene secrets-staged secrets-history eval eval-cases outage throttle dlq-redrive republish-overdue withdraw-consent reconcile $(AREAS)

test: $(AREAS)
	@missing=""; for a in $(AREAS); do [ -d "$$a" ] || missing="$$missing $$a"; done; \
	if [ -n "$$missing" ]; then echo "test: PASSED, but nothing was tested for:$$missing"; \
	else echo "test: PASSED"; fi

check: precommit secrets-history ai-review test
	@echo "check: PASSED"

precommit: hygiene secrets-staged

hooks:
	git config core.hooksPath .githooks
	@echo "hooks: installed (core.hooksPath=.githooks)"

hygiene:
	@sh scripts/hygiene.sh

secrets-staged:
	@sh scripts/secret-scan.sh staged

secrets-history:
	@sh scripts/secret-scan.sh history

# The script of the AI review job in CI, tried with stand-ins for the network,
# in a container that has what the script needs. It is not a product area, so
# it is part of `make check` and not of `make test`.
.PHONY: ai-review
ai-review:
	@sh scripts/check-ai-review.sh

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

# Not a check, and in no check: with LLM_MODE=real it costs money. The key has
# to be in .env, because no program that make starts gets it from the shell.
eval eval-cases:
	@APART="$(APART)" sh scripts/eval.sh $@

# The commands run inside the container of the provider, with its own binary.
# Without SECONDS the binary prints how it is used and fails.
outage throttle:
	@docker compose exec provider /scc $@ $(if $(CHANNEL),$(CHANNEL),all) $(SECONDS)

# These run in the container of the API, which has the addresses of the
# database and of the broker. Without its argument each of them prints how it is
# used and fails.
dlq-redrive:
	@docker compose exec api /scc $@ $(CAMPAIGN)

republish-overdue:
	@docker compose exec api /scc $@ $(CAMPAIGN) $(if $(OLDER_THAN),$(OLDER_THAN),300)

withdraw-consent:
	@docker compose exec api /scc $@ "$(ADDRESS)"

# A container of its own, because no service that runs may see the record of
# the provider. The stack has to run: with its dependencies compose would build
# the provider again and replace the one that is answering.
reconcile:
	@docker compose run --rm --no-deps reconcile $@ $(CAMPAIGN)
