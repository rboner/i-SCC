# Decisions

Dated choices for this project: what was decided, why, and what else was considered. Agent mistakes are in their own section at the end.

## Harness

The working rules and check tools were prepared on 2026-12-23, before the case started, in the commits up to the tag `harness-prep` (commit `51016e0`). The full record of that work is in that commit: `git show 51016e0:DECISIONS.md` prints 36 decisions and 14 agent mistakes, each with its reason. What still holds:

- Secret scan: gitleaks 8.30.1 from a pinned Docker image, in the commit hook and in `make check`. It fails when the scanner read nothing.
- No toolchain on the host: Go, the Go linter and Node run from Docker images pinned by digest.
- Backend checks: `gofmt`, `go vet`, the tests with the race detector, golangci-lint. `make audit` runs govulncheck.
- Frontend checks: `npm ci`, then the project's own `format:check`, `lint`, `typecheck` and `test` scripts, on Node 22.
- Review: three read-only reviewer agents and one contract.
- Deny list for agents: env and key files, `--no-verify`, `reset --hard`, `clean`, `rm -rf`. `git push` was on it until 2026-12-29; the entry below says what changed.
- Commit hook through `core.hooksPath`, installed by `make hooks`.

## Decisions

### 2026-12-29 The harness is cut down for the case

The case brief asks for `make test` with nothing but Docker on the machine, and prefers little and correct documentation to much. The developer answered twelve questions, one decision each:

- `make test` is added and `make check` stays as the development command. Alternative: one command for both.
- The settings check uses a text search of the `deny` list, so the host needs no `jq`. Cost: it does not notice broken JSON.
- The self-test of the check scripts is not kept in the tree. Cost: a changed script has no test here. Alternative: a shortened self-test.
- Findings are decided by the developer in the session. There are no per-change record files. Reason: the raw session records are handed in anyway, and the brief wants to see the developer's own judgement there.
- All three reviewers stay. The developer chose this against the recommendation to drop the Vue reviewer, which had found nothing extra in its test runs.
- `docs/dependencies.md` requires a line only for pinned images and tools. Packages are covered by the lockfile and `make audit`.
- This file starts new, with the short summary above.
- The CI workflow stays and has to be made green after the first push. The tag `harness-prep` has to be pushed by name: a branch push does not send it.
- An AI review job in CI is still wanted. The developer chose this against the recommendation to drop it. The entry below is that job.
- The project repository starts from this repository's history, so the preparation is visible with its real dates. Alternatives: one import commit with a link to a public practice repository, or the same without a link.
- The five rules from the preparation stay in `CLAUDE.md` as working rules. The hazards list of this project starts empty.
- The harness is described in `docs/harness.md`, and `README.md` is for the product.

Also on that day: `make test` no longer needs git, because the two area scripts find the repository from their own location.

The review of the cut reported one blocking and four advisory findings. The developer accepted all five, and they were fixed on the same branch before it went into `main`.

### 2026-12-29 The frontend is React with Material UI

The developer decided to build the frontend with React and Material UI. The case brief, read again on that day, says "Frontend Vue.js" and names neither. The agent pointed this out, and the developer confirmed the choice. Alternative: Vue.js, which the brief names.

Added later on that day: the official case mail allows React and leaves the choice of frontend to the candidate, and where the mail and the case page differ, the mail counts. So React does not depart from what was asked. This is recorded from the developer's word and from section 21 of `docs/design-plan.md`; the mail is not in the repository, and the agent that wrote this paragraph has not read it.

The Vue reviewer is replaced by a React reviewer, `.claude/agents/react-reviewer.md`. Its list was written from the documentation of that day: React 19.3.1 and Material UI 9.6.0, the newest versions in the npm registry, with react.dev and mui.com for the rules and for what version 9 removed. The frontend check needs no change: it runs the project's own four npm scripts, whatever the framework.

### 2026-12-29 An AI review job in CI

The developer chose an API key as the credential. It is the repository secret `ANTHROPIC_API_KEY`, which the developer adds. Alternatives: an OAuth token of a Claude subscription, or workload identity federation, which stores no key. On 2026-12-30 the developer replaced the key by workload identity and the action by one API request; the end of this entry says where the job stands.

The developer named no spending limit, so the agent chose the rest. Each line is open to change:

- Its own workflow file, `.github/workflows/ai-review.yml`, so the key is never in the environment of `make check`.
- The workflow token instead of the Claude GitHub app: nothing to install and no `id-token` permission. Cost: the comments come from `github-actions[bot]`.
- Model `claude-opus-5-6`. Alternative: `claude-sonnet-5-6`, which costs less per token.
- Per run: 20 turns, 10 minutes, and a new push cancels the review that is still running. This caps one run, not a month.
- A review on every push to a pull request. Alternative: only when it is opened, to pay once per pull request.
- `--permission-mode default` with a tool list, so a call that no rule covers is denied. The action's default, auto mode, may pass other calls.
- The session gets the title and the description of the pull request in a file and is told not to read the comments, because anyone can comment on a public repository. `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB` is on, so the key is not in the environment of the commands the session runs.
- The checkout is the head of the branch, not its merge with `main`, so that line numbers match the diff.
- Forks and drafts are skipped, and the job is not a required check.

The review of this job reported one blocking and four advisory findings. The developer accepted all five, and they were fixed on the same branch.

The first runs, on pull request #1 on 2026-12-29, all failed about a tenth of a second after the session started, and the log hid why. What followed was done by the developer with the session that wrote the plan, in pull requests #5, #7 and #8, and their descriptions give the reasons. This entry only says where the job stands now, so that it does not contradict the workflow:

- #5 installed bubblewrap and socat, which the scrub setting needs, printed the reason of a failed session, and replaced the stored key by workload identity: the job shows the Claude API GitHub's identity token for the run and gets a short-lived access token for a service account. The four ids it needs are repository variables, not secrets. The reason then printed was the API's answer 400, "Credit balance is too low".
- #7 replaced Claude Code by one request to the Messages API without tools. By its description the monthly API credit of the plan pays for such a request and not for Claude Code. The reviewer gets the review contract, the title and description of the pull request, and the diff, cut off at 600,000 bytes; it cannot open a file, run a command or post, and the job posts its reply as one comment. So the lines above about turns, the permission mode, the tool list and the scrub setting no longer apply, the job does have the `id-token` permission now, which the line on the workflow token says it does not need, and the installation of #5 is gone again. The price: the reviewer no longer reads the code around the diff.
- The job ran to the end for the first time on #7, where it reviewed its own pull request.
- #8 added a step to `docs/triage.md`: the comment of a finding is marked as resolved when its fix is pushed.

For a few minutes `step-1` had a step of its own for the installation (`3d67e41`), written at the same time as #5 and replaced by a merge of #5. The agent of this session also recorded a cause for the failures before a run had shown one; that is under "Agent mistakes".

### 2026-12-29 The services, the queues and three proofs

The first product step. The developer had decided on Go, PostgreSQL, RabbitMQ 4.4.2 with three queues per channel, and the client `amqp091-go`. The agent chose the rest, and each line is open to change:

- PostgreSQL 18.7. Docker Hub also has 19.0, the first release of its line and without a patch release yet; nothing planned needs it. Alternative: 19.0.
- The PostgreSQL password and RabbitMQ's `guest` user stand in `compose.yaml` as plain text, because the stack has to start without a `.env`. They protect nothing: PostgreSQL publishes no port, RabbitMQ only its management UI on 127.0.0.1. Alternatives: no password at all (`trust`), which the image's documentation advises against and which would make a second database user meaningless; or values in `.env`.
- `make test` starts a RabbitMQ of its own from the service in `compose.yaml`, under a compose project name of its own and without a host port, and removes it with its data. So the image is pinned in one place, the tests meet the settings that `docker compose up` runs, and a running development stack is not touched. Alternatives: `docker run` in the script with a second pin; a container library inside the tests, which needs the Docker socket there; the tests against the development stack, whose queues they would purge.
- A broker test fails without a broker. It does not skip: a skipped test looks like a passed one.
- The hygiene check also reads the images of compose files. Without that, the two new pins would be the only ones that need no line in `docs/dependencies.md`.
- Numbers in a queue's arguments are `int32` and the delivery time is `int64`, never a Go `int`: the client writes an `int` as a 32-bit field and cuts a larger value without an error (`write.go` of v1.17.0).
- The Go module is named after the repository, `github.com/rboner/i-SCC/backend`. Alternative: a short local name.

What the three proofs showed on RabbitMQ 4.4.2, in `backend/internal/broker/broker_test.go`:

1. A message published with a delivery time three seconds ahead, to a quorum queue with a single active consumer, arrived after that time. Fifteen messages delayed by 500 ms arrived between 5 and 12 ms after their time, none before it. Fifteen messages do not show that none ever does: the entry of 2026-12-30 on the audit says what was seen later. So the waiting can stay in the broker, and the fallback, in which the relay holds the outbox row until it is due, is not needed.
2. A message that a consumer rejected reached the dead-letter queue of its channel.
3. The delivery time arrived at the consumer as an `int64`. Written as a Go `int` it arrived as a negative `int32`, at once.

Broken on purpose, each once: without the two dead-letter arguments of the work queues, the exchange and the routing key, proof 2 fails (with only `x-dead-letter-exchange` removed the broker refuses the queue, `routing_key_but_no_dlx_defined`, and every test fails in `Declare`); with an `int` delivery time proofs 1 and 3 fail; without `TEST_AMQP_URL` all four tests fail; a classic queue is refused by the broker, because the other arguments only exist for quorum queues. At first no test caught a queue without `x-single-active-consumer`, without `x-max-length`, without `x-delivery-limit` (either kind of queue), or without `x-dead-letter-strategy` and `x-overflow`.

The review reported two blocking findings, and a run confirmed both. The developer accepted both, and they were fixed on the same branch:

- The untested arguments, reported by both reviewers. A test now declares every exchange and queue again with the designed arguments written out in the test, and the broker refuses a declaration that differs in one of them. Each of the arguments above was removed or changed once more, and the test failed each time, as it did for an exchange that was not durable. It shows that an argument is set, not what it does. Alternative, from the other reviewer: compare the Go tables with literals, without the broker.
- Two overlapping `make test` runs removed each other's broker. It took three decisions, and the two mistakes on the way are under "Agent mistakes" below. First the script stopped when a test broker existed already. The review of that fix found that the check does not hold while the image is being pulled. The agent recommended a pull before the check, and the developer accepted it; the agent then showed by a run that it cannot work. The developer chose a compose project per run, named `scc-test-<pid>`: runs share no broker, network or broker data and can go at the same time. They still share the cache volumes of the Go tools. Cost: a killed run leaves its broker running, and later runs only name it. Alternatives: a lock held as a container name, which Docker gives out once, with one run at a time; or the limit written down and no change.

### 2026-12-29 `git push` moves from denied to asked, and then to no rule

The developer moved `Bash(git push *)` in `.claude/settings.json` from `deny` to `ask`, so the app asks the developer before a push that an agent starts with a command beginning `git push`. The rule came from the practice repository, which had no remote; the log of the preparation gives that as its reason and says that the rule has to move to `ask` once there is a remote (`git show 51016e0:DECISIONS.md`, "Deny list"). This repository has one, and the first pull request needs three pushes. The developer made the edit: an agent may not loosen its own permissions, also when asked to. Cost: an agent can now start a push, and what stops a wrong one is the developer reading the prompt. `CLAUDE.md` says what an agent may push. Alternative: keep the rule and push by hand.

Later on that day, after the three pushes, the developer said that the app had asked before each of them and that it should not ask any more, and removed the `ask` list from the file. The settings of this repository now have no rule for `git push`: the app decides by its own defaults and by the permission mode of the session. No rule is not permission. By the app's documentation a shell command that no rule covers still needs approval in a session in the default mode, and only an `allow` rule takes that prompt away. So the app may ask again; the developer has not added an `allow` rule. What stops a wrong push is the line in `CLAUDE.md`, and it stops an agent that reads it, nothing else. A push with `--force` is not denied by a setting either; the plan and `CLAUDE.md` forbid it. Alternatives: keep `ask`; an `allow` rule; a `deny` rule for `--force`; branch protection on GitHub, which holds for people too, and which GitHub offers for this repository only once it is public.

### 2026-12-29 Every document stays in English

The plan had `README.md` and this file in Turkish, because the brief is Turkish. Asked on that day, the developer first chose a mix and then English for everything. Alternative: those two files in Turkish.

One file is in Turkish: the design plan, `docs/design-plan.md`. The developer decided that it goes into the repository as it was written, with a note above it that says where it comes from and that it is not kept up to date. The agent had recommended that, because the sessions refer to the plan by section and a reader of their records could not follow them without it. Alternatives: leave it outside the repository, or translate it.

### 2026-12-29 From step 2 on: one pull request per step, and no stop after each step

The task for step 1 asked the agent to stop after every step and wait for the developer. After step 1 the developer asked for a pull request per step, opened ready for review and never as a draft, and for the work to go on without a stop unless something is critical: what is open is settled in the review of the pull request. The agent still runs the reviewer agents before it opens a pull request and posts their replies there unchanged. A blocking finding still waits for the developer's decision, as `CLAUDE.md` says; the agent goes on with the next step in the meantime. For step 2 the agent went further and prepared the fixes before that decision: the entry on the schema says how, and that the developer has not confirmed it. Alternative: the stop after every step, as before.

On 2026-12-30 the developer said it again, before leaving the session for the night: "aşırı kritik bir şey olmadıkça devam et devam edebildiğin kadar, zaten mergelerken tekrar üstünden geçeceğiz plandan sapmalar yada öngöremediğimiz durumları sonra tartışırız". In English: go on as far as you can unless something is extremely critical; we go over it again when merging; what departs from the plan, and what nobody foresaw, is discussed later. So fixes for findings keep coming as pull requests of their own before a decision, and the developer decides by merging or not. `docs/triage.md` and `CLAUDE.md` still say that the decision comes first. The agent has not changed them: they are the developer's rules, and the developer has not asked for that change in this session. A stop still happens for what `CLAUDE.md` lists under "Stop and ask".

The plan (section 15) says that the developer writes the provider contract, the state machine of a delivery and the list of guard tests before any agent writes delivery code, and the task of this session told the agent to stop and ask for them. The agent said so, and the developer answered, the same night: "sen plana göre uygun bir şekilde yaz ben gerekirse düzeltirim sabah durma devam et gidebildiğin kadar gitmen önemli yeterli bir review pipelına var plana karşı bir şeyler çıkmadıkça planı bitirip sonra problemleri çözebiliriz". In English: write them as the plan has them, I correct them in the morning if needed; do not stop, getting as far as possible matters, there is enough of a review pipeline; unless something goes against the plan, finish the plan and solve the problems afterwards. So the agent writes the three as drafts from sections 11 and 14 of the plan and marks them as drafts that the developer has not read yet. This departs from section 15 of the plan, by the developer's decision. Alternative: wait for the developer, and lose the night.

### 2026-12-29 The schema, its migrations and the normal form of addresses

The second step. The plan fixes the tables and their columns (`docs/design-plan.md`, section 6); the agent chose the rest, and each line is open to change:

- The schema is a set of SQL files, embedded in the binary and applied by about a hundred lines of own code, `store.Migrate`. Reason: the plan wants hand-written SQL and no ORM, and the code is small enough to explain. Alternatives: a migration library such as golang-migrate or goose, one more dependency.
- `Migrate` takes an advisory lock, because several processes will start at once; applies a file and its record in one transaction; and stops when the database's past does not match the build: a changed file, a missing file, or a new file that sorts before an applied one. Cost: an applied file can never be edited, only followed by a new one.
- Eight of the plan's eleven tables. `deliveries`, `outbox` and `channel_state` are left out, because their states are the delivery state machine, which the developer writes before any sending code. Alternative: all eleven now, from the plan's list of states.
- The database refuses what the code must not write, where one line of SQL can say it: an address that does not have the shape of its normal form, a channel, status or origin that does not exist, a second approved review for a campaign. The address checks are a second net and hold less than the code: a Turkish number without its country code, `5321110001`, passes them. It does not enforce that segment versions are only added and that a content version changes once; that stays with the code. Alternative: triggers.
- `channel_reach` gives a reason, `no_address` or `no_consent`, or nothing. Consent belongs to an address on a channel, so two customers who share a phone number share its consent; no row means no consent.
- The normal form of an e-mail address is trimmed and lower case; of a phone number, digits only, starting with the country code. A Turkish mobile number written without its country code gets it. Any other number has to come with its country code. Limit: a foreign number of exactly ten digits that starts with 5 is not stable under a second normalisation.
- `customers.id` comes from the seed. Nothing else creates a customer.
- No process calls `Migrate` yet: `docker compose up` starts an empty database, and the schema is applied in the tests. The call comes with the first binary.
- The client is `pgx` v5, as the plan says. The tests run against the PostgreSQL that `make test` starts, and every test begins by emptying it.

Broken on purpose, each once, and a test failed for that reason: `Migrate` doing nothing; no comparison of checksums; no transaction around a file and its record; a missing consent row counting as consent; no unique index for the approved review; no check on the e-mail form; a phone number that never gets its country code; an e-mail address that keeps its capitals; the tests without `TEST_DATABASE_URL`; a PostgreSQL that never becomes healthy.

The two reviewers read the step before its pull request was opened and reported six different faults. A run confirmed each of them. The fixes were put up as a pull request of their own on top of the step, one commit per finding, for the developer to decide:

- `Phone` kept the 0 in "+90 (0532) ...", so one phone became two addresses. It now removes a 0 between the country code 90 and the number.
- The address checks of the database accepted `05321110002` and an e-mail address with a newline at the end. They now ask for 8 to 15 digits that do not start with 0, and for a lower-case address with one @ and no space. The first migration was edited in place for that: it had been applied nowhere but in tests.
- `Email` accepted a no-break space inside an address. It now refuses every kind of space.
- The migration lock stayed with the connection when the caller's context ended before the unlock. The unlock now has a context that the caller cannot end.
- No test failed without the migration lock. Two tests do now: one in which another connection holds the lock, one in which six connections migrate an empty database at the same moment.
- Nine checks of the first migration had no test. Each has a row now that the database has to refuse.

The fixes were reviewed as a change of their own. Both reviewers found that the fix for the address checks had taken the test away from another check: the row for a channel that does not exist carried a phone number, which the new address check refuses as well, and every check violation has the same code. They also found three limits of the new checks without a row. Both were confirmed by a run and corrected in the same pull request.

This departs from `docs/triage.md` and from the "Review" section of `CLAUDE.md`, which say that no code is changed for a finding before the developer has decided on it. The agent wrote the fixes first and put them up for the decision, in a pull request that changes nothing until it is merged. Its reason was the developer's instruction not to stop unless something is critical and to settle things in review. That instruction does not name the triage rule, so this is the agent's reading, and a reviewer pointed that out. The developer has to confirm or reject it; until then the rule in `CLAUDE.md` stands as written.

### 2026-12-30 The seed, the catalogue, the first binary and its image

The third step. The plan asks for 5,000 made-up customers from a fixed start, events that follow the day of the seed, shared phones, missing names and cities, long names, and one audience of about 300 per channel that needs only attributes (`docs/design-plan.md`, section 6). The agent chose the rest, and each line is open to change:

- The values of the catalogue, which `README.md` lists. Cities and categories are stored under their Turkish names, loyalty tiers and languages under short English keys. Synonyms and spellings are left for the step that reads them, the rules. Alternative: Turkish names for the tiers too.
- The customers do not depend on the day of the seed, only the events do: birth dates and consent dates are counted from 2026-12-29. So two people who seed on different days have the same customers.
- The shares of cities, tiers and consent are set so that the small audience, silver members in Ankara and İzmir, reaches about 300 addresses per channel: 295 by SMS and 332 by e-mail in a run. A test holds it between 250 and 350.
- The seed writes every address through the package `address` and stops with a panic if that package refuses one: such an address is a fault in the seed's own code, not in its input.
- One binary, `scc`, whose first argument chooses what it does, as the plan says. `migrate` and `seed` are two commands, and `compose.yaml` runs them as two services that exit, one after the other. Alternative: the API migrates when it starts. The image has no shell, so one service cannot run two commands.
- The image is built from the pinned Go image into an empty one: the binary, no certificates, no time zone data. Both are added when code needs them. The hygiene check reads the base images of a Dockerfile, so the pin there cannot differ from the documented one.
- Every test that needs PostgreSQL gets a database of its own, created and dropped by `internal/testdb`. Reason: the tests of different packages run at the same time. Alternative: run the packages one after another.
- `docker compose up --wait` ends with an error at this stage, because `seed` exits and nothing depends on it. It is written down as a limit and goes away with the first service that depends on the seed.
- `.env.example` is unchanged. The binary reads one new variable, `DATABASE_URL`, and `compose.yaml` sets it; it is not a value a person puts into `.env`.

Broken on purpose, each once, and a test failed for that reason: a seed that depends on the clock; a seed that runs again on a full database; events that do not follow the day; fewer silver members; no shared phones; a phone stored without its country code; no long names; a `seed` command that does nothing; an unknown command that is accepted; no check for `DATABASE_URL`. For the hygiene check: a Dockerfile with another digest, and one with a tag and no digest.

The two reviewers read the step before its pull request was opened and reported four blocking and two advisory findings. A run confirmed each. The fixes are a pull request of their own on top of the step, one commit per finding, for the developer to decide; what the entry on the schema says about the triage order holds here too.

- The three cart groups were not what their comments said: a customer of a group could get a purchase on a random day, and in a seeded database 282 of 775 customers with a cart event had one after it. The tests for two of the groups passed without those groups. A customer of a group now has only the events of the group and visits, the events have a generator of their own, and a test counts each case and requires that every customer with a cart event is in exactly one.
- No test failed without the lock of the seed, and none when a failure of `scc` exited with 0. Both have the test the Go reviewer wrote.
- The hygiene check did not see `FROM node AS node` or a lower-case `from`. It reads a Dockerfile line by line now. The older fault that this uncovered is under "Agent mistakes".
- A second `docker compose up` ran the old binary after the source had changed. The two services are built on every start now.
- 1,212 customers had spent less in all than their own purchases add up to. The spend now includes what the customer paid in the events.

### 2026-12-30 An audit of steps 1 and 2

The session that wrote the plan had steps 1 and 2 audited and sent this session what was still open, with the developer's words that this session is to handle it. Each point was a claim until a run here confirmed it. The letters and numbers are those of that message. The fixes are a pull request of their own on top of the stack, for the developer to decide; what the entry on the schema says about the triage order holds here too.

- B1, confirmed. The health check of the broker ran as root. With 0.15 CPUs the broker stopped after 40 seconds: the check came before the broker had written its cookie file, root wrote the file, and the broker could not read it (`eacces`, `BOOT FAILED`). The check now runs as the broker's user through `gosu`, with a timeout of 30 seconds; the same broker is healthy after about 100 seconds. Alternative: a `start_period`, which only stops failures from counting and still runs the check.
- B2, not confirmed, and the check is not changed. Proof 1 fails when a delayed message arrives at all before its time. The auditor saw one of about eighty arrive 25 ms early and did not see it again in 55 more. Here 120 deliveries with a delay of 3 seconds arrived between 1.3 and 431 ms after their time, half of them within 8 ms, and none before it. The broker releases a message by its own clock and the test reads another one, so a message can be early by some milliseconds where a clock is being corrected. The auditor proposes to allow 200 ms; a delivery time sent as `int` arrives 3 seconds early and would still fail. That weakens the proof, and by `docs/triage.md` the finding is unclear, so the developer decides it. What did change: the test logs how long after its time the message came. `go test -v` shows that line; `make test` shows it only when the test fails, so a run that passes leaves no number.
- B3, confirmed. A HUP ended `scripts/check-backend.sh` under dash without its clean-up, and the test services stayed. The script now traps HUP; after one, nothing is left.
- B4, confirmed: the sentence in the entry on the services said less than what was removed in that run. It is corrected above.
- B5: the README named no version of Docker Compose. The reference of Compose and the release notes that were read give no version for the tag `!reset`, so the README says which version was used here, and the script now fails with a line of its own when the tag was not applied or the file cannot be read. Both cases were tried.
- C1 and C3, confirmed. `Phone` dropped every character that is not an ASCII digit, so a number with a digit missing, one too many, an extension, or a digit of another script was stored as another number, and one input changed when it was normalised twice. It now passes over separators only and wants exactly twelve digits of a Turkish number. `Email` accepted NUL, which PostgreSQL does not store, other control characters, a zero-width space and bytes that are not UTF-8.
- C2, confirmed, and C5. Four things had no test that failed without them: the `+` of a number, its shortest length, the primary key of `channel_consents`, and the order in which new migration files are applied. Each has one now and was broken once. A test that waits for the migration lock ends after 30 seconds instead of waiting for Go's ten minutes, and `go test` has a limit of 3 minutes.
- C4, confirmed, and changed after the review of these fixes. `212 123 45 67` was kept as `2121234567`. At first this was left alone, because a rule against it makes `Phone` refuse some of its own results. The Go reviewer then showed the same fault where it costs more: a mobile number without its 0 and with a digit missing or one too many, `532 123 45 6`, was kept as a number of another country. Now a number without a `+` has to be a Turkish one, in one of the four ways it is written: `0090 …`, `90 …`, `05 …` or `5 …`. `00` is taken for Turkey's own code only, and after a `+` the country code does not start with 0. The price: `Phone` is for what a person wrote. A stored number of another country is refused when it is passed again, so the test of stable normal forms holds for Turkish numbers only. One kind is not refused: ten digits that start with 5, such as `5351234567` from `+53 5123 4567`, come back as a Turkish mobile number. So a stored value must never be passed to `Phone` again. Alternative: a normal form with `+`, which changes the checks of the database and every stored number.
- C6 and the two gaps of the plan are not about code of these steps. The database accepts a review that names the segment of another campaign, a failed e-mail text in the place of the SMS text, and the approval of a review whose time is over; the plan does not ask the database to refuse them, so the approval step has to. "The current review of a campaign" has no definition yet. The audience query has no read-only database role yet. They are open for the steps that build the audience query and the approval. The three points of C6 are candidates for the list of guard tests, which the agent drafts now; the entry on going on without a stop says why.

The two reviewers read these fixes and reported four faults, each confirmed by a run and fixed in the same pull request. Two zeros after the country code together with a missing digit still passed, `+90 00532 123 45 6`: the length was right again. `(+90) 532 123 45 67`, a correct number, was refused, because only a `+` as the very first character counted; so were a number with an en dash and one copied with direction marks. The mistyped mobile number is under C4. And the log line of proof 1 does not show when the test passes, which this entry had claimed.

After pull request #7 the AI review job read every pull request of the stack. Most of what it reported on the lower ones is fixed further up, and a note under each of its comments says where. One gap was new: no row tested the parts of the e-mail pattern of the database, two `@` and nothing before or after it. Six rows do now, and with the pattern loosened all six fail. Two of its findings wait for the developer: a test for the check scripts, which the developer cut on 2026-12-29, and a check that every service that is built has `pull_policy: build`. On this pull request it also found that `00532 123 45 67`, a mobile number with one 0 too many, was kept as a number of the country with the code 53. A rule for that one case followed, and the next review found the cases next to it: `+00532 123 45 67` and `00532 123 45 6`. So the rule is one of principle now and no longer a list of cases: without a `+`, only the four Turkish spellings. The price is that `0044 20 7946 0958` is refused; a number of another country needs its `+`.

### 2026-12-30 The rule language of an audience

Section 7 of the plan fixes the language: one level, four types of condition, at most 15 conditions, "everyone" as a scope of its own. What the plan leaves open, the agent chose. Each line is open to change:

- One condition type with a word for its kind, as the model will write it in JSON, and a check that refuses every field the kind does not have. Alternative: a Go type per kind, which the compiler would check and which needs its own JSON reading.
- `Check` returns the rule in the form the rest works with, and a list of problems of two kinds. A value outside the catalogue is its own kind, because the plan treats it differently: it is not sent back to the model for repair. `Compile` runs `Check` itself and refuses a rule with a problem, so nothing can compile a rule that was not checked.
- A catalogue value is found in another case, without its Turkish letters, and under a few other names; the check writes the catalogue's spelling into the rule. The version of the catalogue is 2. A label that only could mean a value, like "sadık müşteri", is deliberately no name: the plan wants the model to report it as unclear. Alternative: exact match only, which would refuse "Istanbul".
- "The last N days" are whole days in Turkey, and the first of them is included: 30 days back from 30 December starts at 00:00 on 30 November. Alternative: N times 24 hours back from the moment of the count, which a screen cannot show as a date. An event after the moment of the count does not count.
- The days are counted with a fixed offset of three hours, which is what Turkey has had all year since 2016. So the binary needs no zone data, and a test compares the offset with the zone database of the test image. Alternative, and the first choice: the zone by its name with Go's zone data compiled in. It was dropped after the review: the image has no zone files, the binary would fail on the first rule if the import were lost, and no test could notice, because the test image has the files.
- An abandoned cart ends with a purchase at or after the last addition, also one in the same second. Alternative: only after it.
- `not_happened` takes no `min_count`, and `cart_abandoned` takes no category; both are refused, not ignored. A window has at most 365 days, an age at most 120 years, a count at most 1,000: the agent's numbers, only to keep nonsense out.
- The audience query runs as the role `scc_audience_reader`: `set local role`, the query, and then the transaction is undone, and the change of role with it. On a connection that is a transaction of its own; inside a transaction of the caller, as an approval will be, it is a savepoint. The plan says `RESET ROLE` in that place. That goes back to the role of the connection, and not to one the caller had set for itself, so the rollback is used: the query only reads, and nothing is lost by undoing it. This departs from the words of the plan and keeps what they are for: the role is given back right after the query, before anything is written. The second migration creates the role and lets it read `customers` and `customer_events`. A role belongs to the whole server, so the migration accepts that it exists already. Without that, 22 tests failed in one run: 25 times with "role already exists", and twice with the error of the unique index, when two databases made the role at the same moment. The migration takes both as "the role is there". In `compose.yaml` the application's user owns the tables and may become any role. A user with fewer rights would need a grant, and the README says so.
- The Turkish sentence is written from the rule by fixed phrases, one line per condition. It says what nobody asked for: the assumed window, that a bound is included, that a customer without a city is in no list, and what an abandoned cart is.

Not in this step: the numbers per channel, which need consent and come with the review; the nine checks of the model's answer, of which only the warning for the pair "added to the cart" and "did not buy" has its function here; and the prompt.

Broken on purpose, each once, and a test failed for that reason: a window that leaves out its first moment, is counted in UTC days, or counts an event after the count; an abandoned cart that ignores a purchase in the second of the last addition, or ends with any purchase in the window; an age counted on the UTC day; `at_most` read as `at_least`; `min_count` and the category ignored; `any` joined like `all`; `not_in` read as `in`; a query that does not become the reader role; a reader role that may read the consent, or write; a value outside the catalogue that passes the check; the Turkish letters not folded. The last one first passed: no row had an i without a dot. It has one now. After the review also: `language` reading the column of the tier; a purchase after the count ending an abandoned cart; the role not given back; an offset of two hours; a count above its limit; a visit worded as a purchase, no addition to the cart worded as no visit, and Turkish without its name; a separate mark kept.

Nothing here measures whether a marketer understands the sentence.

The two reviewers read the step before its pull request was opened. A run confirmed what they reported, and it is fixed in the same pull request:

- No test ran a rule on `language`, so a wrong column would have selected the wrong people unnoticed. No test had a purchase after the moment of the count for an abandoned cart. Three phrases of the sentence were read by no test. Most refusals of a field that a kind of condition does not have were untested: 21 lines, and each of them now fails a test when it is removed.
- A city written with a letter and a separate mark, which is what lower case makes of "İstanbul" in some programs, was not found. Such a mark is dropped now.
- `Audience` committed the transaction it had begun, which on a caller's open transaction would have been the caller's. It takes a connection or a transaction now, and giving the role back got a test: without it the caller's transaction goes on as `scc_audience_reader` and cannot write.
- The README said that the time zones are compiled into the binary. They were not: `cmd/scc` does not use the package yet. The fixed offset above came out of this.

The AI review of the pull request then found two more things. The folding of ğ, ü, ö, ç and â had no test; it has one. And `reset role` gave back the role of the connection, not the caller's own; the rollback above came out of this, with a test in which the caller has a role of its own.

Open, for the step that reads the answer of the model: a writer of a new rule can set the mark of an assumed window together with 30 days, and the sentence then says that nobody named the window. The answer of the model has to be read without that mark.

### 2026-12-30 The provider contract, the states of a delivery and the guard tests, as drafts

Section 15 of the plan reserves three documents for the developer, to be written before any agent writes sending code. The developer asked the agent to write them from the plan and to go on; the entry "From step 2 on" has the words. They are `docs/provider-contract.md`, `docs/delivery-states.md` and `docs/guard-tests.md`. Each says at its top that it is a draft by the agent which the developer has not read.

- They restate sections 11 and 14 of the plan in English and add nothing to the design. Where the plan leaves something open that the code will need, the document has a last section that names it as the agent's addition or reading: the shape of the HTTP request and of its answers, the words in the provider's record, how the six calls are counted, and which further guards could join the three the plan names.
- The sending code is written against these three files. A correction by the developer is made in the file first and in the code after it.
- Alternative: no documents, and the code written from the plan directly. Then the developer would have nothing short to correct, and the plan's rule would be dropped and not only delegated.

### 2026-12-30 The mock provider

Written against `docs/provider-contract.md`, which is still a draft. The agent's choices, each open to change:

- A PostgreSQL server of its own, the service `provider-db`, with its own user. Section 5 of the plan says that the provider has a database and a user of its own and that the application cannot write to its record. The first version had the database on the application's server, where every service connects as the superuser, so that sentence was not true; the reviewer found it. On a second server the application's user does not exist: a login with the application's name and password is refused. Alternatives: a plain user for the application on one server, which touches the migrations, the reader role and how the tests connect; or a schema in the application's database, which puts the record into the hands of the code it is to check. The price is one more container.
- The provider still creates its database when the server it is given does not have it, as the server of the tests does not.
- A pool of connections, `pgxpool`, because requests are answered at the same time. It is part of pgx and brings two modules that pgx itself requires: `github.com/jackc/puddle/v2` and `golang.org/x/sync`. The commit message has the five points for both.
- The limit is a list of the moments of the last acceptances for each channel, in memory. A restart empties it. A request is compared with the moments within a second on both sides of its own, and a moment is kept for two seconds, because requests that overlap reach the limit in another order than they arrived. A request that turns out to be a repeat gives its room back. Alternative: counting in the database, which is one more query for every request.
- Inside the third step of the contract the order is: a throttle, an injected fault, the provider's own limit. The contract does not order these three.
- An injected retryable error is a 500 and an outage a 503, so that the two can be told apart in a log; the sender treats both alike.
- An outage or a throttle is switched on over HTTP and kept in the provider's database, so that it outlives a restart. `make outage` runs the binary inside the provider's container, because the image has no shell and no curl; the healthcheck of the container is the binary as well. Nobody is checked: the provider publishes no port.
- A lost answer writes the first bytes of an answer and then closes the connection, after the key is stored. A connection that closes without a byte makes Go's own client send the request again, and the sender would not see the loss. A mixed `Retry-After` takes turns between the two forms.
- The line of the record is written before the answer waits, and without the sender's context, so a sender that gives up is recorded all the same. `Retry-After` is counted from the moment of the answer, so that a date has not passed after a slow answer; a date is rounded up, but not past the 60 seconds.
- An outage or a throttle lasts a day at most. A larger number of seconds is refused: past what a duration can hold, its end would lie in the past and the command would report a success that did nothing.
- `compose.yaml` passes the settings of the mock through from the environment of `docker compose up`. Their names belong into `.env.example` as well; the agent's settings do not let it edit that file, so that is left to the developer.
- The default rates of the faults are the agent's numbers; the README lists them. `PROVIDER_FAULTS=off` is for the tests of the sending path that want none.
- Asked to stop, the provider gives open requests five seconds and then cuts off what is left, and that is no failure. The first version returned the error of the shutdown. `make check` caught it once: a connection on which no request had come kept the server waiting past the five seconds, and the command ended with an error. A test now holds such a connection open.

Broken on purpose in a copy of `backend/`, each once, and a test failed for that reason: the key looked at before the outage; an answer in an outage that waits; a second that starts at each full second; a key that is there taken again; the subject left out of what a message is; the parts of a message run together; a date rounded down; no upper bound for the wait; a throttle before the key; a lost answer that is answered; a restart that forgets an outage; a refused request that keeps its key.

A run of the stack: the provider is healthy, a message is `accepted` and then `replayed`, both get 503 in an outage, a throttle of an hour answers 429 with `Retry-After: 60`, and a key that was accepted before still gets its 200 in the throttle.

The two reviewers read the step before its pull request was opened, and a run confirmed what they reported. Fixed in the same pull request: the limit was passed when a request that arrived earlier reached it later; a request that turned out to be a repeat kept its room, so the provider refused before it had accepted a hundred; a request whose sender gave up during a slow answer was missing from the record; a lost answer on a connection that had been used before was hidden, because Go's client sent the request again by itself; the date of a `Retry-After` had passed after a slow answer and could lie past the 60 seconds; an unreadable request got 400 in an outage; a very long outage was accepted and never began; `NaN` was read as a rate; and the slow answer, the spread of the delay and every valid setting had no test. Each fix has a test that fails without it. The reviewer's last finding, that the application could write to the provider's record, is what moved the provider to a server of its own; a run showed the application's login refused there.

The AI review of the pull request then found more, and each was confirmed by a run and fixed. A request that reached the limit more than a second behind a later one could no longer be checked against the moments around it; it is refused now. A value that PostgreSQL cannot store as text, a NUL or bytes that are not UTF-8, made the record fail with a 500; it is a 400 now, with a cleaned line in the record. An outage did not come first for a body with one field of the wrong kind. `PROVIDER_FAULTS=off` forgot how long a slow answer takes. Rates of a 429, a retryable and a permanent error that add up to more than 1 are refused, because one roll of the dice decides between them. And two behaviours had no test: the second look at the key after a refusal by the limit, and going on when the sender gives up while the database is busy.

A third AI review, of the fixes, found two more, and a run confirmed both. A key of some thousand bytes that do not compress passed every check and then could not be written, into the keys or into the record, because PostgreSQL does not index a text of that size: a 500 on every try, for a request that can never succeed, and no line in the record. A key has 255 bytes at most now, a longer one is a 400, and the record keeps its first 255 bytes. And the branch that makes a conflict out of another message under a key that is being accepted at that moment had no test: the test of a conflict was sequential, and the tests with two requests at once sent the same message twice.

A fourth found three more, again confirmed by a run each. Bytes that are not UTF-8 inside the body went through: Go's decoder replaces each with the same sign and says nothing, so the provider accepted the message, and a second request with another such byte under the same key was a `replayed` where a conflict was due. The body is read first now and checked before it is decoded. The promise that an answer may finish when the provider is told to stop had no test: the only test of the stop held a connection without a request, which a provider that cuts everything off satisfies too. And giving a place in the second back when the database fails after it was taken had no test. A body of more than 1 MiB is not read; that limit is in `docs/provider-contract.md` now. Not tested: that the binary turns a SIGTERM into that stop. The tests end the context themselves. The test of the stop uses a slow answer of five and a half seconds; its first version stopped the provider inside the 20 ms of an ordinary answer and failed in `make check`, where the machine is busy and the answer was there first.

A fifth found the same fault through another door, and two gaps. Half of a pair of `\u` escapes is plain ASCII in the body and becomes the same replacement sign in the decoder, so the check of the bytes did not see it. The rule is now about what comes out of the decoder: a value that holds the replacement sign is not read. That is one rule for both doors, and it refuses a text that holds the sign on purpose; the contract says so. A body over the limit was promised a 400 and had no test, and its first megabyte was decoded, so a whole message followed by padding got a 503 in an outage; such a body is not decoded any more. And the SIGTERM, which the entry above left untested: a test starts the provider as a process of its own, sends the signal and wants exit code 0. With the signal not turned into a stop, the process ends as `signal: terminated`.

A sixth found no input that the provider handles wrongly, and one order without a test: inside the third step a throttle comes before an injected fault, and both before the limit, so that an injected answer takes no place in the second. A test holds that now; with the limit asked before the dice, or the dice before the throttle, it fails.

A seventh found one fault and three behaviours without a test. `make outage SECONDS=0` stored the moment of the command as the end, so a request that had arrived a little earlier and was still being read found an end after its arrival and was answered and recorded as in an outage that nobody had switched on; the same for a throttle. Zero seconds store no moment now. Without a test were: a request for which the dice say "lost" and which then turns out to be a repeat or a conflict, the command when the provider refuses it, and the defaults themselves, which every test of the limit had set for itself. Each has a test, and with its guard taken out the test fails.

Not tested: the limit against a real clock and real load. The tests use a clock that stands still; a hundred requests a second arrive only with the test of two workers in the sending step. Nor that the time in the record is the moment of arrival when the database is slow: in the tests nothing passes between the arrival and the record.

### 2026-12-30 The tables of the sending path and the steps of a message

The third migration has `deliveries`, `outbox` and `channel_state`, and `internal/delivery` has the steps of `docs/delivery-states.md` as functions on PostgreSQL. That document is the agent's draft and the developer has not read it yet. No broker is involved here; the relay and the consumers are the next step. Choices, each open to change:

- The id of a delivery is a random UUID, and it is the idempotency key. Alternative: a counter, which is shorter to read and repeats when a database is made again while the provider keeps its keys.
- `Enqueue` runs in the transaction of its caller, the approval, and refuses a campaign that is not a draft or has no recipient.
- A claim decides in this order: stale, consent gone, channel paused, row not due, claimed. The plan names the four outcomes and does not say whether a withdrawn consent or a pause comes first. Consent first means that a customer who withdrew is skipped now, not when the channel opens again.
- A message whose id cannot be a UUID is stale, like one whose row does not exist: neither may become an error, because an error keeps a message in its queue.
- The next attempt is a whole millisecond, as the plan says, because the header for the broker carries no more. It is rounded up, so that a row is never due before the moment a `Retry-After` named.
- A claim says when a message has no row at all, which the plan wants in the log, apart from the other stale messages.
- Every step undoes its transaction, when it was not committed, with a limit of five seconds that does not depend on the caller's context: a database that has stopped answering must not hold a worker there.
- The wait before a repeat takes its unit and its random half from the caller, so a test can make it short and exact.
- The sweeper ends at most a hundred attempts in one transaction and passes over rows that another sweeper has locked; its caller runs it until it finds none. A lease has run out after the moment it names, not at it.
- The table says what one line of SQL can say: one row for an address on a channel in a campaign, at most six calls, a final state exactly when there is a time of the end, a lease exactly in the state `sending`.

Not in this step: the relay, the consumers, the rate limiter, taking rows out of the dead letter queue, publishing overdue rows again, and the approval itself, of which only its last step, writing the rows, is here. A claim that came too early reports that; counting it is for the worker.

Broken on purpose in a copy of `backend/`, each once, and a test failed for that reason: a claim that does not read consent, takes a message for another attempt, ignores a pause or the time a row is due; a result without the lease; a permanent error that goes to the dead letter queue; a dead row that forgets that it may have arrived; a seventh call; a next attempt that is not a whole millisecond; a `Retry-After` that is ignored; a pause that gets shorter; a lease that ran out counted as an ordinary failure, or a moment early; a campaign completed with a row that waits for a repeat, or kept open by a dead row; a campaign enqueued twice; and four of the checks of the table removed. A lease of 19 seconds first passed, because the tests use the constant; a test pins the two numbers of the plan now.

The two reviewers read the step before its pull request was opened. They found no wrong change of state. What they found is fixed in the same pull request: nothing tested the locks that keep two workers apart, because every test made its calls one after the other on one connection; tests with two connections now make two claims, a late result and a sweeper, two sweepers, and a completion check and a row that is put back meet, and each fails without its lock. A mark that a message may have arrived had no test for a later, certain failure. A result without a kind was only tested for a claim that was over. An error text that PostgreSQL cannot store kept the result from being written. The rollback of a step had no time limit. And the skip of a row wrote the time of its end apart from the one function that is meant to.

The AI review of the pull request found two more, both confirmed by a run. No test made the caller give up in the middle of a step: without `context.WithoutCancel` the rollback gets a context that is over, and pgx then closes the connection without rolling back; a test now ends the caller's context right before the clean-up and fails for that reason. And a row whose address is no longer the customer's was skipped as "consent withdrawn", although nobody withdrew consent: the row now keeps the word of `channel_reach`, `no_consent`, or `address_changed` when the view has no row for the address.

A second AI review found one line of the table of transitions that was only half tested: every test that reached a skip claimed a row that had never been called. A row that waits for its repeat and loses its consent has a test now. With the skip limited to rows that were never called, or with the count of calls set to nothing at the skip, that test fails.

A third, advisory: a message that came before its row was due, on a channel that was paused at that moment, was told to wait for the end of the pause and was not called early, although it was. The claim now names the later of the two moments and says that the message was early, so that a pause does not hide a broker that holds nothing.

## Agent mistakes

The 14 from the preparation are in the commit named above.

### 2026-12-29 A relative `cd` let both area checks pass without checking

To take git out of `make test`, the agent replaced `git rev-parse --show-toplevel` with `cd "$(dirname "$0")/.."` in the two area scripts. With `CDPATH` exported, that `cd` may enter another folder and prints where it went, so `top` was wrong: the script printed "no checks yet" and exited 0 while `backend/` existed. The agent had broken four things on purpose to test the change, and none of them was the environment of the shell. Both reviewers found the fault by reading, and a run confirmed it. Fix: `CDPATH= cd ...` in both scripts. The line under "Hazards" in `CLAUDE.md` is the rule.

### 2026-12-29 The first AI review job could have posted the API key

The agent wrote the job with the allow rules `Bash(gh pr view:*)` and `Bash(gh pr comment:*)`, with the API key in the environment of every command, and with the comments of the pull request in reach. On a public repository a stranger's comment could then have asked the session to post its environment. The agent had thought only about text written by the author of the pull request. The reviewer found it by reading the action's files; no run was possible. Fix: the comments are not read, the key is removed from the environment of commands, and `docs/harness.md` names what is left of the risk. Rule: an allow rule that ends in `:*` allows every argument, so for a session that holds a secret, ask what any argument could send out.

### 2026-12-29 A second test run removed the broker of the first

The agent gave the test broker a fixed compose project name, `scc-test`, and let every run begin by removing whatever carried that name, so that a killed run could not block the next. It did not record the alternative, a name per run. It broke the change on purpose in several ways (a broker that never becomes healthy, an interrupt in the middle of a run, tests without the broker's address), and none of them was a second run at the same time. The reviewer found the fault by reading. A run confirmed it: the first of two overlapping runs failed on correct code, with a message that blamed Docker. It then happened unplanned, when a `make test` that the agent had not started ran at the same time as its own. First fix: the script looked for a test broker, stopped with a message when one existed and removed nothing. It did not hold, as the next entry says. Fix: every run has a compose project of its own, so there is no shared name left. Rule: when a check creates something under a fixed name, run it twice at once before calling it done.

### 2026-12-29 The agent recommended a fix that could not work

The review of the first fix found that a second run passes the check while the first is still pulling the RabbitMQ image, because Compose creates the container only after the pull. It suggested a pull before the check. The agent passed that on as its recommendation without following two runs through it, and the developer accepted it. Before writing it, the agent saw that a second run would wait for the same download and reach the check together with the first. A run confirmed the part that could be tried: two runs started at the same instant both passed the check and both failed on correct code, one with a container name conflict and one without its broker. The scenario with a missing image could not be run, because a container the agent had not started was using the image. The agent wrote nothing and went back to the developer, who chose a project per run. Rule: before recommending a fix for a race, walk two runs through the fixed code, and try the finding's own scenario against it where that is possible.

### 2026-12-30 Two faults in step 2 that the agent's own tests did not show

`Phone` turned "+90 (0532) 123 45 67" into a number that does not exist, and `Migrate` could leave with the migration lock when its context ended. The agent had tested the spellings of a phone number it thought of, one prefix at a time, and never one with the country code and the inner 0 together. It had released the lock with the context of the caller, which is the one context that may already have ended. Both reviewers found the first by reading, the Go reviewer the second, and wrote the test that shows it. Rules: test a normaliser with inputs that carry two of its prefixes at once; clean up with a context that the caller cannot end.

### 2026-12-30 The pin check accepted an image by its bare name

`scripts/hygiene.sh` looked for a pin anywhere in `docs/dependencies.md`. The text of that file names images in its other columns, `node`, `golang`, `postgres`, `rabbitmq`, so `FROM golang` or `image: postgres` passed with no pin at all. The check dates from the preparation; the agent of this session extended it twice, to compose files and to Dockerfiles, and tried it each time with a wrong digest and with a tag, never with a bare name. It showed when a reviewer's case, `FROM node AS node`, still passed after the fix written for it. Fix: only the Pin column counts. Rule: when a check searches a document for a value, say which part of the document, and try the shortest value that could match by accident.

### 2026-12-30 The cart groups of the seed were not what their comments said

The agent built three groups of customers for the rule "added to the cart and did not buy" and then let a loop add purchases on random days to every customer, also to these. Its tests asked only whether some customer matched each pattern, and the largest group matched two of them by accident. A reviewer found it by reading; a query on a seeded database confirmed it. Rule: a test of built data counts each group and checks that nothing falls outside the groups.

### 2026-12-29 A spending limit per API key was stated from memory

The same change said in `docs/harness.md` that a monthly limit is set for the API key. The documentation says it is set for an organisation or a workspace. The reviewer listed the sentence as not checked, and the agent then read the documentation. Fix: the sentence is corrected. Rule: a statement about a product is checked in its documentation before it is written down.

### 2026-12-30 The agent recorded a cause of the AI review failure that no run had shown

The AI review job failed a tenth of a second after its session started, and its log hid the reason. The agent of this session first told the developer that the cause was probably the key or the credit of its workspace. Then the session that wrote the plan reported that Claude Code does not start without bubblewrap. The agent added the installation and wrote into this file that the cause was found and that its own first guess had been the mistake. It wrote that before the run with the installation had finished. That run failed as well. The step of pull request #5 that prints the reason showed why: the API answers 400, "Credit balance is too low". And the runner had bubblewrap already. So the credit is in the way, as first guessed, and whether the installation was needed is not known. Rule: record a cause when a run has shown it, not when the fix for it is written. And when a log hides the reason, make the job print the reason before guessing.

### 2026-12-30 The agent wrote a comment on a pull request that was not its own

The agent expected its next pull request to get the number 5. It named a file after that number and passed 5 to `gh pr comment` in the same command that created the pull request. Another session had opened #5 a few minutes earlier, so the new one became #6, and the replies of the reviewers went onto #5. The agent deleted that comment and posted the replies on #6. The description of #4 named #5 as the place of the fixes until it was corrected. Rule: the number of a pull request is read from the output of `gh pr create`, in a command of its own, before anything uses it. `CLAUDE.md` says the same of hashes and versions.

### 2026-12-30 The agent committed on a failed check, because `&&` tested the filter

The agent ran `make check 2>&1 | grep ... && git add ... && git commit`. `make check` failed, on a new test that was unsteady on a busy machine; `grep` found its lines and ended with 0; the commit was made (`cb62e38`, on `step-5-provider`, not pushed at that moment). This is the working rule in `CLAUDE.md`, word for word: do not pipe the check into a filter before `&&`. The rule was written after the first such mistake and the agent had used the same line several times since, each time with a check that happened to pass. The history is not rewritten; the commit after it fixes the test. From here on a check writes to a file, its exit status is kept, and the commit depends on that status.

### 2026-12-30 The mock provider was only tested one request at a time

The agent wrote the provider, which answers many requests at once, and tested it with requests that came one after the other and a clock that stood still. All tests passed, twelve deliberate faults were each caught, and the stack ran. The two reviewers then found four faults that only show when requests overlap: more than the limit in one second when an earlier arrival reached the limit later, room in the limit that a repeat never gave back, a request missing from the record when its sender gave up, and a lost answer that Go's client hid by sending again on a used connection. Rule: for code that serves at the same time, at least one test has two requests overlap, and a limiter gets a case that is out of order. "Each fault I thought of is caught" says nothing about the faults nobody thought of; that is what the second reader is for.

The agent then did it again the same night. It wrote the steps of a message, whose whole point is that two workers do not both take a row, tested them on one connection, and wrote "no test makes two transactions meet" under "not tested" in the description of the pull request. Both reviewers asked for those tests, and one wrote them. Naming a gap is not closing it: a rule that was written down an hour earlier is applied to the next piece of code, before the review and not after it.
