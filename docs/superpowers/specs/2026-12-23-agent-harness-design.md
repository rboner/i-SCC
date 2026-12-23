# Agent harness for a small greenfield repository: design

Date: 2026-12-23. Status: approved by the developer on 2026-12-23.

## Intent

Set up the working rules for building a product with coding agents before any product code exists: one deterministic check command, a short context file, one independent reviewer with one review contract, a written record of how review findings were judged, and guardrails for secrets and dependencies.

The harness is tried out in this practice repository first. It will later be carried into a 7-day project built with Claude Code: a Vue frontend, a Go or PHP backend (not decided yet), PostgreSQL, Docker Compose, and tests that run without a real Claude API key. In that project `README.md`, `DECISIONS.md` and the exported Claude sessions are read for how the problem was approached and how agent output was verified. The reviewers of that project test judgment about when the agent is wrong. So the harness has to make that judgment visible and stay small enough to explain line by line.

## Goals

- Every deterministic check runs through one command, the same way locally, in the commit hook and in CI.
- Each change gets one independent look from an agent that has not seen the working session.
- Every blocking finding is verified in the code and then accepted or discarded in writing.
- Secrets stay out of agent context and out of commits.
- A dependency suggested by an agent is verified before it is added.
- Every file in the harness has a reason the developer can state in one sentence.

## Non-goals

- Product code of any kind.
- Multi-step delivery pipelines, multi-agent debates, automatic cleanup that edits code, automatic extraction of rules from reviews.
- An AI review job in CI. It is deferred, see "Deferred".
- Installing language toolchains. Go and PHP are not installed on this machine. Docker and Node 22 are.

## Anti-goals

- A setup that looks bigger than the product it serves.
- Rules that nobody can trace to a real mistake or a real requirement.
- Text copied from any other repository. Everything is written fresh for this one.
- A reviewer that repeats what a linter or formatter already enforces, or that invents findings because it was asked to find something.
- A check that passes silently when nothing was checked.

## Constraints

- Time box: half a day. After that the harness changes only in response to a real mistake.
- Local git only. No remote, no push.
- The backend language is undecided, so language-specific parts stay a skeleton that says what is missing.
- System `make` is GNU Make 3.81. Keep the Makefile compatible with it.
- Look up the current Claude Code documentation for settings, permission rules, hooks, skills and subagent definitions before writing them. Do not rely on memory for their syntax.

## Approaches considered

1. **Lean set (chosen).** Seven small pieces, listed below. One reviewer, one contract, one check command.
2. **Port a large existing setup** with many review skills, a reviewer-versus-adversary debate, delivery pipelines and a rule extractor. Rejected: such a setup serves a team and a mature codebase, costs more to rebuild and tune than it saves in one week, and hides the step by step judgment the session exports should show.
3. **CI first**: deterministic CI plus an AI review job, with few local pieces. Rejected for now: there is no remote yet, an AI review job needs real pull requests before its noise can be judged, and local review plus written triage leaves the clearer trail. It returns as a deferred item.

## What gets built

### 1. `make check`

One entry point for format, lint, type check and tests. The commit hook may run a faster subset if the full run is slow, and the Makefile says which. Model calls in the future product go through an interface with a fake implementation, so tests never need a real API key.

Until the backend language is chosen, the Makefile has the targets and the structure for per-area checks (backend, frontend), runs what already exists (secret scan and cheap repository hygiene), and prints which areas have no checks yet.

Done when: `make check` exits 0 on the clean repository, exits non-zero when a failing check is introduced on a throwaway branch, and names the unconfigured areas in its output.

### 2. `CLAUDE.md`

Under 60 lines. Exact commands, the hazards that really exist, forbidden patterns, off-limits paths, how a dependency gets added, when to stop and ask, and pointers to the review contract and the triage procedure. Procedures live in skills or docs, not here.

A hazard line is added only after the agent actually got that thing wrong, together with a `DECISIONS.md` entry that says what happened.

Done when: the file is under 60 lines and every line points to a command that works or a rule that is enforced or checked somewhere.

### 3. Review contract

One file that every reviewer points to and nothing restates. It defines:

- one severity scale and one rule for what blocks: a confirmed bug, a security problem, a leaked secret, or a missing test for new behaviour blocks; everything else is advisory;
- what a finding must contain: file and line, the concrete failure (which input or state, what visibly goes wrong), and a minimal direction for the fix;
- what is not a finding: anything a linter or formatter enforces, style preference, praise, speculation without a failure scenario;
- that "no findings" is a valid result;
- one output format.

Start with about ten general rules. Project-specific rules are added only from findings that proved true.

Done when: the reviewer references the file by path and contains no second copy of its rules.

### 4. Reviewer

A skill that starts a fresh agent with no session history and read-only tools. The restriction is set in the agent's tool configuration, not only in its instructions.

Input is a short packet: what was asked, a summary of the change, the changed files or diff range, the decisions to validate, and the check results. The reviewer treats the summary as a claim to verify. It checks first whether the change does what was asked, then quality. For each new or changed test it asks whether the test would still pass if the implementation did nothing. Output follows the contract.

Done when: on a throwaway branch with a small sample change that contains one planted bug and one test that passes against a no-op, the reviewer reports both with file and line; and on a small clean change it reports no findings. Record both runs, then delete the branch.

### 5. Triage and `DECISIONS.md`

A procedure for handling review findings. Each blocking finding is verified in the code first, with a throwaway test when the claim is not obvious. Then one outcome is written down: accept, accept with a different fix, discard, or unclear. No code changes before the triage is written.

`DECISIONS.md` at the repository root holds dated decisions (decision, reason, alternatives) and a section for agent mistakes: what the agent got wrong, how it was caught, and what changed as a result (a rule, a test, or nothing).

Done when: the planted-bug run from piece 4 has a written triage, and `DECISIONS.md` has its first real entries, including the tool and layout choices made during this setup.

### 6. Least privilege and secrets

- Project settings for Claude Code with a small deny list: env files and other files that hold secrets, off-limits folders, and destructive commands.
- A secret scan that runs in the commit hook and in CI with the same configuration.
- `.env.example` with names and no real values. `.env` is ignored by git.
- Commit hooks versioned in the repository and installed by one command, without adding a runtime the project does not otherwise need.

Done when: a commit that contains an obviously fake secret is blocked by the hook, and an agent's attempt to read a dummy `.env` is denied. If the denial can only be verified in a new session, say so and give the exact manual check.

### 7. Package rule

Before a dependency is added on an agent's suggestion, confirm that it exists in the official registry under that exact name, that it is the intended project, that it is maintained, that its licence is suitable, and that it is needed at all. Commit the lockfile. Write one line per added dependency with the reason.

Language-specific audit commands are added when the backend language is chosen.

Done when: every tool introduced by this setup, starting with the secret scanner, has such an entry.

### Also

- A CI workflow that runs `make check` and the secret scan on pull requests and on pushes to the main branch. It cannot be exercised until a remote exists. Mark it as untested in the README.
- `README.md`: what the harness is, how to run it, the order in which a change meets its parts, and what is deliberately absent.

## Left to the builder

File names and layout, the hook mechanism, the secret scan tool, the names of the severity levels, whether triage is a skill or a document, and the sample change used for the acceptance checks. State each choice in `DECISIONS.md`.

## Deferred until real code exists

- A behaviour check on the running Docker Compose app: one to three cases whose result could be false, performed against the app, with each write read back.
- An advisory AI review job in CI, triggered by a label. It loads the contract from the base branch, checks who asked for the review, holds a token that can read and comment only, has turn and time limits, and reports a failed run as "not reviewed", never as clean.
- Narrow rules for a mistake that repeats: a lint rule or a test first, a short review checklist only if it cannot be automated.

## Open decisions (developer)

- Backend language: Go or PHP.
- When to create a remote, and whether it is public or private.
- Pull requests or direct commits.
- Whether the AI review job in CI is wanted, with which credential and which spending limit.
- Which personal skills, plugins and connectors stay enabled in project sessions.
