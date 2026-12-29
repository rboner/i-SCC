# Decisions

Dated choices for this project: what was decided, why, and what else was considered. Agent mistakes are in their own section at the end.

## Harness

The working rules and check tools were prepared on 2026-12-23, before the case started, in the commits up to the tag `harness-prep`. The full record of that work is at that tag: `git show harness-prep:DECISIONS.md` prints 36 decisions and 14 agent mistakes, each with its reason. What still holds:

- Secret scan: gitleaks 8.30.1 from a pinned Docker image, in the commit hook and in `make check`. It fails when the scanner read nothing.
- No toolchain on the host: Go, the Go linter and Node run from Docker images pinned by digest.
- Backend checks: `gofmt`, `go vet`, the tests with the race detector, golangci-lint. `make audit` runs govulncheck.
- Frontend checks: `npm ci`, then the project's own `format:check`, `lint`, `typecheck` and `test` scripts, on Node 22.
- Review: three read-only reviewer agents and one contract.
- Deny list for agents: env and key files, `git push`, `--no-verify`, `reset --hard`, `clean`, `rm -rf`.
- Commit hook through `core.hooksPath`, installed by `make hooks`.

## Decisions

### 2026-12-29 The harness is cut down for the case

The case brief asks for `make test` with nothing but Docker on the machine, and prefers little and correct documentation to much. The developer answered twelve questions, one decision each:

- `make test` is added and `make check` stays as the development command. Alternative: one command for both.
- The settings check uses a text search, so the host needs no `jq`. Cost: it does not notice broken JSON.
- The self-test of the check scripts is not kept in the tree. Cost: a changed script has no test here. Alternative: a shortened self-test.
- Findings are decided by the developer in the session. There are no per-change record files. Reason: the raw session records are handed in anyway, and the brief wants to see the developer's own judgement there.
- All three reviewers stay. The developer chose this against the recommendation to drop the Vue reviewer, which had found nothing extra in its test runs.
- `docs/dependencies.md` requires a line only for pinned images and tools. Packages are covered by the lockfile and `make audit`.
- This file starts new, with the short summary above.
- The CI workflow stays and has to be made green after the first push.
- An AI review job in CI is still wanted. The developer chose this against the recommendation to drop it. Not written yet: it needs a credential and a spending limit.
- The project repository starts from this repository's history, so the preparation is visible with its real dates. Alternatives: one import commit with a link to a public practice repository, or the same without a link.
- The five rules from the preparation stay in `CLAUDE.md` as working rules. The hazards list of this project starts empty.
- The harness is described in `docs/harness.md`, and `README.md` is for the product.

Also on that day: `make test` no longer needs git, because the two area scripts find the repository from their own location.

## Agent mistakes

None yet in this project. The 14 from the preparation are at the tag.
