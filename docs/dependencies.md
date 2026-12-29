# Dependencies

## Rule

Before adding a dependency (a package, a container image, a CI action, a tool), confirm five things. Use the registry and the source repository as evidence, not an agent's memory.

1. It exists in the official registry under exactly this name.
2. It is the intended project: owner and source repository match.
3. It is maintained: last release, not archived.
4. Its licence is suitable.
5. It is needed at all.

Then pin it. For a package that means committing the lockfile. For an image, a CI action or a tool it means a tag with its digest or commit, and one line below with the reason.

`make check` fails when one of these has no line here with the same pin: an image or a Go tool that a script names (`IMAGE=`, `GO_TOOL=`), an action or a container image that a workflow names (`uses:`, `container:`, `image:`), the image of a service in a compose file (`image:`), and the base image of a stage in a Dockerfile (`FROM`). Packages in `go.mod` and `package.json` get no line here: their lockfiles pin them.

The frontend is an npm project in `frontend/`. Commit `package-lock.json` with `package.json`: `make frontend` fails without it.

The backend is Go. Commit `go.sum` with `go.mod`. After adding or updating a Go module, run `make audit`: it fails when the code can reach a function with a known vulnerability.

## Entries

| Dependency | Pin | Reason | Checked |
| :- | :- | :- | :- |
| gitleaks, container image | `ghcr.io/gitleaks/gitleaks:v8.30.1@sha256:c00b6bd0aeb3071cbcb79009cb16a60dd9e0a7c60e2be9ab65d25e6bc8abbb7f` | Secret scan in the commit hook, `make check` and CI | 2026-12-23: image named in the README of `gitleaks/gitleaks`, same GitHub organisation; MIT; not archived, last release 2026-03-21, security patches only; needed because the design requires a secret scan |
| actions/checkout, GitHub action | `actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1` (v7.0.1) | Checks out the repository in CI | 2026-12-23: owned by the `actions` organisation on GitHub; MIT; not archived, release 2026-07-20; needed because CI cannot run `make check` without the code |
| claude-code-action, GitHub action | `anthropics/claude-code-action@bbf0250c9672175517039bce8e01e0ec1dfc7b23` (v1.0.298) | AI review of a pull request in CI, posted as comments | 2026-12-29: repository of the `anthropics` organisation on GitHub, read through the GitHub API; MIT; not archived, last push 2026-12-29, v1.0.298 is the newest tag and names a commit of 2026-12-12, the same one the moving tag `v1` named that day; needed because the developer wants a second review in CI. When it runs it downloads Bun and its own packages. |
| Go toolchain, container image | `golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a` | `gofmt`, `go vet` and `go test -race` for `backend/`, without installing Go | 2026-12-23: `golang` in Docker Hub's `library` namespace, built from `docker-library/golang`; Go 1.27.5 is the current release on go.dev; Go and the image source are BSD-3-Clause; image updated 2026-12-20; needed because Go is not installed and the backend is Go |
| golangci-lint, container image | `golangci/golangci-lint:v2.16.0@sha256:8e228091f8898f4c47250baee41ec2a45efe3a4e8d34872a3d041b05ce86ff93` | Linter in `make backend`: unchecked errors, unused code and what staticcheck finds | 2026-12-23: image of the `golangci` organisation on Docker Hub, built from `golangci/golangci-lint`; v2.16.0 is the latest release, dated 2026-12-09; not archived; GPL-3.0, which is acceptable for a tool that is only run and never linked or shipped; needed because the developer is new to Go and asked for a linter beyond `go vet` |
| govulncheck, Go tool | `golang.org/x/vuln/cmd/govulncheck@v1.11.0` | `make audit`: known vulnerabilities in the Go modules the backend uses | 2026-12-23: v1.11.0 is the latest version on proxy.golang.org, dated 2026-12-10, from `go.googlesource.com/vuln`, mirrored at `golang/vuln`; BSD-3-Clause; not archived; `go run` verifies the download against the Go checksum database; needed because the design asks for an audit command once the backend language is chosen |
| Node.js, container image | `node:22.24.0-slim@sha256:c88745c2d38bc82ba20d2bdfdb18423b1d2b8968dbcfc6dbae140044ed14b31e` | `npm ci` and the frontend's own check scripts, without installing Node or the tools on the host | 2026-12-23: `node` in Docker Hub's `library` namespace, built from `nodejs/docker-node`, MIT, not archived; image updated 2026-12-19; the image reports Node v22.24.0; needed because the frontend's tools run on Node |
| RabbitMQ, container image | `rabbitmq:4.4.2-management@sha256:bd8ae0ca680050c08d3497cbb1a95b486257d3c1266baf0f67cbbf42c3742f14` | The message broker: the `rabbitmq` service of `compose.yaml`, which is also the broker the Go tests run against | 2026-12-29: `rabbitmq` in Docker Hub's `library` namespace; the image names `docker-library/rabbitmq` as its source (MIT, not archived); RabbitMQ itself is MPL-2.0 by the `LICENSE` file of `rabbitmq/rabbitmq-server`, where v4.4.2 is the latest release, dated 2026-12-14; image built 2026-12-28; needed because the design keeps the queues in a real broker, and a delivery time per message needs a quorum queue of RabbitMQ 4.4 |
| PostgreSQL, container image | `postgres:18.7@sha256:6ffe8a1f493d046f17c6ba72238347d9b9c63bf90d1dd385ecee394942eaf8bc` | The database: the `postgres` service of `compose.yaml` | 2026-12-29: `postgres` in Docker Hub's `library` namespace; the image names `docker-library/postgres` as its source (MIT, not archived); PostgreSQL itself is under the PostgreSQL licence, a permissive one, by the `COPYRIGHT` file of `postgres/postgres`; 18.7 is the newest 18.x tag, image built 2026-12-19; needed because the design keeps every record in PostgreSQL. `DECISIONS.md` says why not 19.0 |
| bubblewrap and socat, Ubuntu packages | not pinned: the version in the archive of the runner's Ubuntu | The AI review job in CI: Claude Code isolates with them the commands it runs when the key is removed from their environment. The pinned action installs the same two for runs that strangers can start, and skips that for this job | 2026-12-30: both are in the `main` component of the Ubuntu archive, by the Launchpad API; the runner's image had bubblewrap 0.11.1 already, and the job added socat 1.8.1.1; they are only run on the CI runner, never shipped. A package of the runner's distribution cannot be pinned by digest, and its version follows the runner image. |

Prerequisites that this setup uses but does not add: git, GNU Make, Docker.
