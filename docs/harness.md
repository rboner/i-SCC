# Harness

Working rules and check tools for building this project with coding agents.

They were prepared on 2026-12-23, before the case started, in the commits up to the tag `harness-prep` (commit `51016e0`). That commit still holds what was cut on 2026-12-29: the self-test of the check scripts, 16 review records, the acceptance results, and a decision log with 36 decisions and 14 agent mistakes. `git show 51016e0:DECISIONS.md` prints the log.

## How a change meets the parts

1. A session starts. Claude Code loads `CLAUDE.md` and applies the deny list in `.claude/settings.json`.
2. The work is done. A pinned image or tool needs a line in `docs/dependencies.md`, and a new or updated Go module a run of `make audit`.
3. `make check` runs hygiene, the secret scan and `make test`.
4. The `review-change` skill writes the diff to `.review/` and starts the `reviewer` agent, plus the `go-reviewer` or `react-reviewer` when such files changed. They have no session history, can only read, and reply in the format of `docs/review-contract.md`.
5. The session that wrote the change verifies each blocking finding, decides about it in writing and fixes what is true, as `docs/triage.md` says. The developer looks at the decisions when they merge.
6. `git commit` runs the hook, which runs `make precommit`: hygiene and a secret scan of the staged changes.
7. CI runs `make check` and `make audit`. For a pull request from a branch of this repository, a second workflow asks Claude for a review by the same contract and posts it as comments.
8. A choice that had an alternative, or a mistake an agent made, gets an entry in `docs/decision-log.md`.

## Files

| File | Why it exists |
| :- | :- |
| `Makefile` | One place for the commands: `test`, `check`, `precommit`, `hooks`, `audit`. |
| `scripts/check-backend.sh` | Go checks and the module audit from pinned images, so Go is not installed on the host. It starts the RabbitMQ and the PostgreSQL that the Go tests talk to, from `compose.yaml`, and removes them. |
| `scripts/check-frontend.sh` | `npm ci` and the frontend's own four check scripts from a pinned Node image. |
| `scripts/eval.sh` | Measures the model, or only checks its cases: `make eval`, `make eval-cases`. In no check, because a real run costs money. |
| `scripts/secret-scan.sh` | One pinned secret scanner for the hook and `make check`. It fails when the scan did not happen. |
| `scripts/hygiene.sh` | Rules that need no toolchain: no tracked secret files, names only in `.env.example`, a short `CLAUDE.md`, read-only reviewer agents, an installed hook, a recorded pin for every tool, every compose image and every base image of a Dockerfile, the root certificates in the image, and the refusal of briefs inside the repository by `scripts/eval.sh`. |
| `.claude/settings.json` | Denies agents the secret files and the usual destructive commands. It has no rule for `git push`: `CLAUDE.md` says what an agent may push. |
| `.claude/agents/` | Three reviewers whose only tools are Read, Grep and Glob. |
| `.claude/skills/review-change/` | How the working session hands a change to the reviewers. |
| `docs/review-contract.md` | The one definition of severity, of a finding and of the reply format. |
| `docs/triage.md` | Who decides on a finding, and how. |
| `docs/dependencies.md` | The rule for adding a dependency, and one line per pinned image or tool. |
| `.github/workflows/` | `check.yml` runs `make check` and `make audit`. `ai-review.yml` is the AI review of a pull request. |

## Limits

- Deny rules match the text of a command and the paths given to file tools. They prevent the usual accident. They are not a sandbox.
- Nothing in the settings stops an agent from pushing, with or without `--force`. `CLAUDE.md` forbids a push the developer did not ask for and every forced one, and that holds only for an agent that follows it. On GitHub two rules protect `main` since 2026-12-31, the day the repository became public. "main keeps its history": nobody deletes it or pushes to it with force, without exception. "main changes by tested pull requests": it changes by a pull request with a merge commit, and only when `check` has passed. An administrator can pass over the second rule when merging a pull request, and an agent that uses the developer's account is one, so there it is `CLAUDE.md` again that holds it back. The other branches have no rule.
- A person can skip the hook with `git commit --no-verify`. CI is the second line.
- The secret scanner reads what git prints as a diff, with the key formats of its pinned version. It does not scan files that git treats as binary, and its own configuration skips some paths, `package-lock.json` among them.
- `make frontend` runs whatever the four npm scripts say. It cannot tell a real linter from a script that prints a line, and a script that writes fixes repairs a copy and passes.
- `make audit` reports a vulnerability only when non-test code can reach the affected function.
- A `make test` that is killed cannot remove its RabbitMQ and PostgreSQL, which keep running in a compose project named `scc-test-<pid>`. Later runs print its name and the command that removes it. They do not remove it, because they cannot tell it from the services of a run that is still going. The name is unique among the processes of one machine, not across containers that share one Docker daemon.
- The check scripts have no tests in this tree, except `scripts/ai-review.sh`, whose test is a part of `make check`. The others were tested before the cut, and the tests are at the tag.
- Nothing forces a review to happen, and a reviewer is an agent. The developer reading the diff is the check that counts.
- The AI review in CI is advice, not a gate. It is one request to the Claude API without tools: the model gets the review contract, the title and the description of the pull request, and the diff, and the job posts its reply as a comment. The model cannot open a file, run a command or post by itself. There is no stored key: the job exchanges GitHub's identity token for a short-lived access token. The comments of a pull request are not sent, because on a public repository anyone can write one, and forks and drafts are skipped. What is left: the reply is posted unchanged, so text in a diff can still try to shape the comment; and the reviewer sees only the diff, not the code around it.
- One run of the AI review is capped by its time limit of 10 minutes, by the 40,000 tokens the reply may have and by the 600,000 bytes of diff that are sent; that caps a run, not a month. A monthly limit is set in the Claude Console for an organisation or a workspace. The service account of the job belongs in a workspace of its own with a low limit, so that the job costs at most that.

## Not run yet

- The CI workflow first ran on 2026-12-29, on the push of `main` and on pull request #1, and passed. The run with the broker step showed three of the four things that were to be confirmed: the job has Docker with Compose, the scan line said 68 commits, and the job took 2 minutes 18 seconds with nothing cached, inside its ten-minute limit. `make audit` ran there too. Not tried yet: that a pull request with a fake key fails.
- The AI review workflow first ran to the end on pull request #7, on 2026-12-29 UTC, and posted one comment in the format of the contract. Every run before that failed before the model answered. Not confirmed since the job became one API request: that a draft and a fork are skipped (a draft was skipped by the job as it was before), and what one run costs; the job prints the token counts of each run in its log. The trial of a leaked key that this line asked for no longer applies: the job has no stored key, and the model has no tools.
