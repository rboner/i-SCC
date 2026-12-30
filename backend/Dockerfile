# The one image of the backend: the binary scc and nothing else.
#
# The build stage is the Go image that the checks use, with the same pin.
# `make check` fails when a pin here has no line in docs/dependencies.md.
FROM golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
WORKDIR /src
# The modules first: this layer is built again only when go.mod or go.sum change.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Without cgo the binary needs no library of the image it runs in.
RUN CGO_ENABLED=0 go build -trimpath -o /scc ./cmd/scc

# No base image: no shell, no package manager, nothing but the binary.
FROM scratch
COPY --from=build /scc /scc
# The certificates of the authorities, from the same image. Without them no
# call to the Claude API can be made: the binary would trust nobody.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
# Not root. The number has no entry in a user file, and needs none.
USER 65532:65532
ENTRYPOINT ["/scc"]
