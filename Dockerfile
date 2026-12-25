# syntax=docker/dockerfile:1

# One image runs every process: `api` (the default), `worker`, `migrate`
# and the `admin` commands. Base images are pinned by digest so a build is
# the same today and in a year; Dependabot proposes the updates.

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src

# Dependencies first, so a change to the code does not download them again.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download && go mod verify

COPY . .
ARG VERSION=dev
ARG TARGETOS TARGETARCH
# A static binary with no C library, so the runtime image needs nothing
# but the binary. -trimpath keeps the builder's paths out of it.
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/twixt ./cmd/twixt

# Distroless static: CA certificates, time zones and an unprivileged user.
# No shell and no package manager, so there is little to attack and
# nothing to patch but the binary.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/twixt /twixt
# How a server deploys this image travels inside it: the script is copied
# out and run, so the steps always match the version they deploy.
COPY deploy/host /deploy
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/twixt"]
CMD ["api"]
