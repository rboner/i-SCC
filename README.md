# Project

There is no product code in this repository yet. This file is a placeholder: the first product change replaces it with the setup steps, a short architecture summary and the known limits.

What exists is the harness for working with coding agents: check commands, reviewer agents and working rules. It was prepared before the case started, and `docs/harness.md` describes it, including where the record of that preparation is.

## Commands

Needs Docker, GNU Make and git.

```bash
make hooks
```

```bash
make test
```

```bash
make check
```

`make hooks` installs the commit hook and is needed once per clone. `make test` runs the checks of `backend/` and `frontend/` and needs only Docker. `make check` adds hygiene and the secret scan, and fails until `make hooks` has been run.
