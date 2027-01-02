# The one image of the application: the binary scc, the page it serves, and
# nothing else.
#
# The build stages are the Go and the Node image that the checks use, with the
# same pins. `make check` fails when a pin here has no line in
# docs/dependencies.md. The folder of the page comes as a second build context
# with the name "frontend"; compose.yaml gives it.
FROM node:22.24.0-slim@sha256:c88745c2d38bc82ba20d2bdfdb18423b1d2b8968dbcfc6dbae140044ed14b31e AS page
WORKDIR /src
# The packages first: this layer is built again only when they change.
COPY --from=frontend package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
# By name, so that packages installed on the host never get in.
COPY --from=frontend index.html tsconfig.json vite.config.ts ./
COPY --from=frontend src ./src
RUN npm run build

FROM golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
WORKDIR /src
# The modules first: this layer is built again only when go.mod or go.sum change.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Without cgo the binary needs no library of the image it runs in.
RUN CGO_ENABLED=0 go build -trimpath -o /scc ./cmd/scc

# No base image: no shell, no package manager.
FROM scratch
COPY --from=build /scc /scc
# The certificates of the authorities, from the same image. Without them no
# call to the Claude API can be made: the binary would trust nobody.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=page /src/dist /web
ENV WEB_DIR=/web
# Not root. The number has no entry in a user file, and needs none.
USER 65532:65532
ENTRYPOINT ["/scc"]
