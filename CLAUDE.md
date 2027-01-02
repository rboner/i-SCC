# CLAUDE.md

Working rules for agents in this repository. `docs/harness.md` explains the parts, `DECISIONS.md` the reasons, and `docs/decision-log.md` every choice.

## Commands

- `make test`: the checks of `backend/` and `frontend/`. Needs Docker and nothing else.
- `make check`: hygiene, the secret scan and `make test`. Run it before calling a change done.
- `make hooks`: installs the commit hook, which runs `make precommit` (hygiene, secret scan of staged changes). Needed once per clone; `make check` fails until it is done.
- `make audit`: known vulnerabilities in the Go modules of `backend/`. Run it after adding or updating a Go module. It needs the network, so it is not part of `make check`.

The backend is Go and lives in `backend/`. `make backend` runs `gofmt`, `go vet`, the tests with the race detector and `golangci-lint` from pinned Docker images, so Go is not installed on the host. For the tests every run starts a RabbitMQ and a PostgreSQL of its own from `compose.yaml` and `compose.test.yaml`, in a compose project named `scc-test-<pid>`, and removes them on exit, so runs can go at the same time. A killed run leaves them running: later runs name its project and do not remove it, and neither should an agent whose run it was not. A test that needs a service fails without `TEST_AMQP_URL` or `TEST_DATABASE_URL`, it does not skip. It fails if `backend/` has no `go.mod`, a second `go.mod`, or no test that Go can find. The frontend is React with Material UI, an npm project in `frontend/`. `make frontend` runs `npm ci` and then its npm scripts `format:check`, `lint`, `typecheck` and `test` from a pinned Node image. It fails if `package.json`, `package-lock.json` or one of those four scripts is missing.

## Architecture

- `compose.yaml` runs PostgreSQL and RabbitMQ and needs no `.env`. Six more services come from the image of `backend/Dockerfile`: `migrate`, then `seed`, which run once and exit; `api`, the HTTP API and the page on port 8080; `worker`, twice, which publishes the outbox and sends what the queues hold; `llm-mock`, which answers the `api` in the place of Claude unless `LLM_MODE` is `real`; and `provider`, the mock of the SMS and e-mail provider, which keeps running and has a PostgreSQL server of its own, `provider-db`, that no application service is given the password of. Two more services of that image run for one command and never by themselves: `eval` for `make eval`, and `reconcile` for `make reconcile`, which alone has a login to the record of the provider, and one that can only read. `make outage` and `make throttle` act on `provider`. `make dlq-redrive`, `make republish-overdue` and `make withdraw-consent` repair a campaign by hand.
- `backend/` is one Go module. `internal/broker` is the only place that names exchanges, queues and their arguments: `Declare` creates the exchanges `notifications` and `notifications.dlx` and, for each of the channels `sms` and `email`, the quorum queues `send`, `retry` and `dlq`. The arguments of an existing queue cannot be changed, so changing one means deleting the queue. Connect with its `Dial`: the client sets no time limit on a write. A delivery time is built by `DeliverAt` and is an `int64`: the client cuts a Go `int` in a table to 32 bits without an error. `internal/store` holds the schema as SQL files in `migrations/`, applied once and in order by `Migrate`. A file that has been applied is never edited: a change is a new file. Its view `channel_reach` is the one definition of who can be reached, and why not. `internal/address` gives the normal form in which every e-mail address and phone number is stored; the database checks only the shape of that form, so a writer still has to normalise. `cmd/scc` is the one binary; its first argument chooses what it does. `internal/provider` is the mock provider: the sending code may rely on `docs/provider-contract.md` and on nothing else about it. Only `internal/reconcile` reads its record, for `make reconcile`. `internal/metrics` writes `/metrics`. `internal/delivery` moves a row of `deliveries` between its states, as `docs/delivery-states.md` says; a change of state and the outbox row for its message are one transaction. `internal/relay` publishes the rows of `outbox` and marks them afterwards, so a message can arrive twice. `internal/sweeper` ends attempts whose worker is gone and completes campaigns, `internal/deadletter` clears the queue after a redrive. `internal/worker` takes a message through its six steps; `internal/sender` is its call to the provider, and the only code that knows the provider's HTTP statuses. `internal/campaign` is a campaign before it is sent: a review keeps what would go out, and the approval, one transaction, sends exactly that or answers with what has changed; `internal/api` is HTTP around it and decides nothing, and `internal/web` serves the page next to it. `internal/catalog` holds the values an attribute can have and their other names. `internal/segment` is the rule language of an audience: only what `Check` passes is compiled, `Compile` builds the query from fixed pieces with every value as an argument, and `Audience` runs it as the read-only role `scc_audience_reader`. `internal/system` tests the binary with every part in a process of its own. `internal/seed` writes the made-up customers, the same rows on every run. `internal/eval` holds the briefs the model is measured with: their words never go into a prompt, and `internal/evalrun` measures it (`make eval`, `docs/eval.md`). `internal/llm` is the only place that talks to Claude, and `internal/mockclaude` stands in for it; `internal/audience` reads a brief: the model proposes, its checks decide what is used. `internal/writer` has a text written, and `internal/content` alone decides what a text may hold and makes the message of it. A test that needs PostgreSQL takes a database of its own from `internal/testdb`, and one that needs RabbitMQ a virtual host of its own from `internal/testbroker`. `frontend/` is the page: React, TypeScript, Material UI, no store. It decides nothing: what is allowed, what a text is and who gets it comes from the API, and `src/words.ts` turns the API's codes into Turkish. A new code of the API needs its words there.

## Working rules

Each comes from a mistake an agent made while the harness was prepared. `docs/harness.md` says where those are recorded.

- A denied tool call is an answer. Do not reach the same thing through a script or another tool.
- A tool that exits 0 may have checked nothing. `scripts/secret-scan.sh` fails on the scanner's error line for that reason: keep that guard. For any new check, break the thing on purpose and see the check fail, for its own reason.
- Join a check and the step that depends on it with `&&`, and do not pipe the check into a filter first: the `&&` then tests the filter.
- Copy commit hashes, versions and digests from command output. Do not type them from memory.
- A check that reads the repository through git obeys the repository's own git settings. Override the settings it depends on, and make it fail when it read nothing.

## Hazards

Only things an agent got wrong in this project, each with an entry under "Agent mistakes" in `docs/decision-log.md`.

- A relative `cd` obeys `CDPATH` and prints the folder it entered. In a script, write `CDPATH= cd ...` when the result is used.

## Never

- Read, print or edit `.env`, `.env.*`, `secrets/`, `*.pem` or `*.key`. Variable names go in `.env.example`, without values.
- Run `git commit --no-verify`, `git reset --hard`, `git clean` or `rm -rf`. Push anything the developer did not ask you to push in this session, or push with `--force`: the settings of this repository have no rule for `git push` any more, so this line is what stops a wrong push.
- Call the real Claude API from a test. Model calls go through an interface with a fake implementation; `make` removes `ANTHROPIC_API_KEY` from the environment of every check.
- Add an allowlist entry to `.gitleaks.toml` or weaken a check without an entry in `docs/decision-log.md` in the same commit.
- Pin a Docker image, CI action or tool without its line in `docs/dependencies.md` (`make check` fails then), or add a package without confirming the five points in that file and committing the lockfile.

## Review

- Every change gets one independent review before it goes into `main`. Use the `review-change` skill. For a change with Go files it also starts the `go-reviewer`, and for one with React files (`.tsx`, `.jsx`) the `react-reviewer`.
- What counts as a finding is defined in `docs/review-contract.md` and nowhere else.
- Show every reviewer reply to the developer unchanged. The session that wrote the change verifies each blocking finding, decides about it in writing and fixes what is true, as `docs/triage.md` says. The developer looks at these decisions when they merge, and can change one.
- A reviewer's reply does not replace the developer reading the diff. Say what changed and where, so that they can.

## Stop and ask when

- a secret or credential is needed;
- a check fails and the only fix you see is to change the check;
- the request conflicts with a decision in `DECISIONS.md` or in the log;
- a review finding is still unclear after you tried to verify it.

## Records

`docs/decision-log.md` gets a dated entry for every choice that had an alternative, and an "Agent mistakes" entry whenever an agent gets something wrong. `DECISIONS.md` stays on two pages and changes only with a choice that shapes the project.
