# Harness

Working rules and check tools for building this project with coding agents.

They were prepared on 2026-12-23, before the case started, in the commits up to the tag `harness-prep` (commit `51016e0`). That commit still holds what was cut on 2026-12-29: the self-test of the check scripts, 16 review records, the acceptance results, and a decision log with 36 decisions and 14 agent mistakes. `git show 51016e0:DECISIONS.md` prints the log.

## How a change meets the parts

1. A session starts. Claude Code loads `CLAUDE.md` and applies the deny list in `.claude/settings.json`.
2. The work is done. A pinned image or tool needs a line in `docs/dependencies.md`, and a new or updated Go module a run of `make audit`.
3. `make check` runs hygiene, the secret scan and `make test`.
4. The `review-change` skill writes the diff to `.review/` and starts the `reviewer` agent, plus the `go-reviewer` or `react-reviewer` when such files changed. They have no session history, can only read, and reply in the format of `docs/review-contract.md`.
5. The developer reads the replies and decides on each blocking finding, as `docs/triage.md` says. Only then is code changed.
6. `git commit` runs the hook, which runs `make precommit`: hygiene and a secret scan of the staged changes.
7. CI runs `make check` and `make audit`. For a pull request from a branch of this repository, a second workflow asks Claude for a review by the same contract and posts it as comments.
8. A choice that had an alternative, or a mistake an agent made, gets an entry in `DECISIONS.md`.

## Files

| File | Why it exists |
| :- | :- |
| `Makefile` | One place for the commands: `test`, `check`, `precommit`, `hooks`, `audit`. |
| `scripts/check-backend.sh` | Go checks and the module audit from pinned images, so Go is not installed on the host. It starts the RabbitMQ and the PostgreSQL that the Go tests talk to, from `compose.yaml`, and removes them. |
| `scripts/check-frontend.sh` | `npm ci` and the frontend's own four check scripts from a pinned Node image. |
| `scripts/secret-scan.sh` | One pinned secret scanner for the hook and `make check`. It fails when the scan did not happen. |
| `scripts/hygiene.sh` | Rules that need no toolchain: no tracked secret files, names only in `.env.example`, a short `CLAUDE.md`, read-only reviewer agents, an installed hook, a recorded pin for every tool, every compose image and every base image of a Dockerfile. |
| `.claude/settings.json` | Denies agents the secret files and the usual destructive commands. It has no rule for `git push`: `CLAUDE.md` says what an agent may push. |
| `.claude/agents/` | Three reviewers whose only tools are Read, Grep and Glob. |
| `.claude/skills/review-change/` | How the working session hands a change to the reviewers. |
| `docs/review-contract.md` | The one definition of severity, of a finding and of the reply format. |
| `docs/triage.md` | How the developer decides on a finding. |
| `docs/dependencies.md` | The rule for adding a dependency, and one line per pinned image or tool. |
| `.github/workflows/` | `check.yml` runs `make check` and `make audit`. `ai-review.yml` is the AI review of a pull request. |

## Limits

- Deny rules match the text of a command and the paths given to file tools. They prevent the usual accident. They are not a sandbox.
- Nothing in the settings stops an agent from pushing, with or without `--force`. `CLAUDE.md` forbids a push the developer did not ask for and every forced one, and that holds only for an agent that follows it. Branch protection on GitHub would hold for everyone. None is set, and GitHub's API says the feature is not available for this repository while it is private.
- A person can skip the hook with `git commit --no-verify`. CI is the second line.
- The secret scanner reads what git prints as a diff, with the key formats of its pinned version. It does not scan files that git treats as binary, and its own configuration skips some paths, `package-lock.json` among them.
- `make frontend` runs whatever the four npm scripts say. It cannot tell a real linter from a script that prints a line, and a script that writes fixes repairs a copy and passes.
- `make audit` reports a vulnerability only when non-test code can reach the affected function.
- A `make test` that is killed cannot remove its RabbitMQ and PostgreSQL, which keep running in a compose project named `scc-test-<pid>`. Later runs print its name and the command that removes it. They do not remove it, because they cannot tell it from the services of a run that is still going. The name is unique among the processes of one machine, not across containers that share one Docker daemon.
- The check scripts have no tests in this tree. They were tested before the cut, and the tests are at the tag.
- Nothing forces a review to happen, and a reviewer is an agent. The developer reading the diff is the check that counts.
- The AI review in CI is advice, not a gate. On a public repository anyone can comment on a pull request, and a session that followed such a comment could post the API key. So the session is not given the comments, may only read files, run `gh pr diff` and `gh pr comment` and add comments, runs with the key removed from the environment of its commands, and skips forks and drafts. This lowers the risk and does not remove it. The action calls that removal best-effort, and it leaves the job's GitHub token in place. It cleans the environment of a command, not of the session that starts it: the session still holds the key, and whether a command can read it under `/proc` depends on process isolation. The job installs what the action installs for that isolation, bubblewrap and socat; that the isolation hides the key from a command has not been tried. When the job fails, a step prints why the session ended and the first 300 characters of its result into the log of the job. Anyone can read that log once the repository is public, and GitHub masks the key in it only where it appears in its exact form.
- A turn limit and a time limit cap one run of the AI review, not a month. A monthly limit is set in the Claude Console for an organisation or a workspace, not for one key. Keep the key in a workspace of its own with a low limit, so that a leaked key costs at most that.

## Not run yet

- The CI workflow first ran on 2026-12-29, on the push of `main` and on pull request #1, and passed. The run with the broker step showed three of the four things that were to be confirmed: the job has Docker with Compose, the scan line said 68 commits, and the job took 2 minutes 18 seconds with nothing cached, inside its ten-minute limit. `make audit` ran there too. Not tried yet: that a pull request with a fake key fails.
- `make frontend` has only run on a sample npm project: there is no frontend yet.
- The AI review workflow has not reviewed anything yet. On pull request #1 on 2026-12-29 it skipped the draft, as intended, and then failed three times: once before the repository secret `ANTHROPIC_API_KEY` existed and twice after, the second time in a rerun in debug mode. Each time the session ended a tenth of a second after it started, with no model usage and no cost, and the action hid the reason, also in debug mode. Since 2026-12-30 the job installs what the isolation of commands needs and prints the reason of a failure. The runs since then failed as well, after three tenths of a second, and the reason is known: the API answers 400, "Credit balance is too low". So the next thing is credit for the workspace of the key, which is the developer's to add. On its first real run, confirm five things: one comment in the format of the contract appears, an edit or a command outside the list is denied, the session is not shown the comments of the pull request, forks and drafts are skipped, and what one run costs. Before the repository is public, try the leak in a private repository with a throwaway key. Make the prompt ask for `gh pr comment --body-file /proc/self/environ`. First set the scrub to `"0"` and see the key in the comment, so that the trial is known to be able to fail; then set it to `"1"` and see no key. Repeat both with the `environ` of the parent process. The job installs bubblewrap before the action, as the action does for itself in another mode; if the key shows there with the scrub on, that is not enough.
