# Build the web application.
#
# A separate stage so its toolchain never reaches the final image: the result
# is a directory of static files, and nothing about Bun or Node is needed to
# serve them.
FROM oven/bun:1-alpine AS web

WORKDIR /src

# The workspace's manifests first, so an install is cached independently of
# source changes.
COPY package.json bun.lock ./
COPY apps/web/package.json apps/web/
COPY packages/types/package.json packages/types/
# The shared layer, whose own dependencies the web application's build needs:
# it owns the stylesheet and the Tailwind plugin that compiles it, so a build
# without them fails while resolving the layer's configuration.
COPY packages/ui/package.json packages/ui/
# --ignore-scripts because postinstall installs git hooks, which is a
# developer convenience that needs git and has no meaning in an image.
RUN bun install --frozen-lockfile --ignore-scripts

COPY packages/ packages/
COPY apps/web/ apps/web/
# What is new in each version, which the build puts among the served files.
COPY whats-new.json ./
# The guides the help pages show, their text and their pictures.
COPY docs/ docs/

# Generated rather than built: the application is client-rendered, so this
# produces static files with no server of its own — which is what lets the Go
# server serve them from the same origin as the API.
# Empty means "the host this was served from", which is what a container
# always wants: the server serves the application, so the API is on the same
# origin whatever address somebody reaches it at.
#
# Without this the build takes the development default of localhost:8080 and
# bakes it in, so every image ships a client that calls that address — right
# only for as long as the server happens to be on 8080, and a networking
# fault everywhere else.
ENV NUXT_PUBLIC_API_BASE=""
RUN cd apps/web && bun run generate

# Build the server.
#
# Built from the repository root so the build context includes the VERSION
# file: the binary must report the same version as every other artifact from
# this commit.
FROM golang:1.27-alpine AS build

# Build arguments are injected by the release workflow. They are empty in a
# local build, which is why buildinfo treats them as optional.
ARG VERSION=""
ARG COMMIT=""
ARG BUILD_TIME=""

WORKDIR /src

# Copy the module files first so dependency download is cached independently
# of source changes.
COPY server/go.mod server/go.sum ./
RUN go mod download

COPY server/ ./

# CGO is disabled so the result is a static binary that runs on a distroless
# or scratch base. -trimpath and the empty build ID keep builds reproducible.
RUN CGO_ENABLED=0 go build \
    -trimpath \
    -ldflags="-s -w -buildid= \
      -X github.com/AnoRebel/baraza/server/internal/buildinfo.Commit=${COMMIT} \
      -X github.com/AnoRebel/baraza/server/internal/buildinfo.BuildTime=${BUILD_TIME}" \
    -o /out/baraza-server ./cmd/baraza-server

# Run the server.
FROM alpine:3.21 AS runtime

# ca-certificates is needed for outbound TLS (federation, link previews,
# webhooks). tzdata so timestamps render in the operator's zone.
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -u 10001 -h /home/baraza baraza \
    # Created here, owned by the unprivileged user, because Docker copies the
    # ownership of an image directory onto a fresh named volume mounted over
    # it. Without this the volume arrives owned by root and the server — which
    # deliberately does not run as root — cannot write an attachment to it.
    && mkdir -p /var/lib/baraza/attachments \
    && chown -R baraza:baraza /var/lib/baraza

COPY --from=build /out/baraza-server /usr/local/bin/baraza-server

# The web application, served by the server from this same origin. Same origin
# is what keeps the session cookie first-party: served from another host, a
# browser treats it as third-party and, under SameSite=Lax, declines to send it
# back.
COPY --from=web /src/apps/web/.output/public /usr/share/baraza/web

# Runs unprivileged: the server needs no root capability, and an unprivileged
# container limits what a compromise reaches.
USER baraza
WORKDIR /home/baraza

EXPOSE 8080

# The health endpoint reports database reachability, so this detects a server
# that is running but cannot serve.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget --quiet --tries=1 --spider http://127.0.0.1:8080/api/health || exit 1

ENTRYPOINT ["baraza-server"]
