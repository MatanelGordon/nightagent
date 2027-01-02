# NightAgent in a container that runs no coding agent itself. Every prompt goes
# over SSH to Claude Code, Codex or another harness on a different machine,
# through remote/nightagent-ssh. See docs/DOCKER.md.
#
#   docker build -t nightagent .

FROM golang:1.26.12-alpine3.24 AS build
WORKDIR /src
# Dependencies are vendored, so the build never downloads anything.
ENV GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local
# An image build has no other sessions to wait for (scripts/heavy-lock.sh).
ENV NIGHTAGENT_LOCK_DISABLE=1
# The build runs in the Docker daemon, which knows no nice and no limit of the client:
# docker build --build-arg GOMAXPROCS=2 . keeps it to two CPUs.
ARG GOMAXPROCS
COPY go.mod go.sum ./
COPY vendor/ vendor/
COPY *.go ./
COPY templates/ templates/
COPY web/ web/
RUN CGO_ENABLED=0 go build -mod=vendor -trimpath -buildvcs=false -ldflags='-s -w' -o /out/nightagent .

# The runtime has NightAgent, the SSH wrapper, the SSH client and GNU tar, which
# unpacks the files that come back. Certificates come with the base image.
# There is no claude, codex, copilot, pi or Node here.
FROM alpine:3.24
RUN apk add --no-cache openssh-client-default tar \
 && addgroup -S -g 10001 nightagent \
 && adduser -S -D -u 10001 -G nightagent -h /home/nightagent -s /sbin/nologin nightagent \
 && install -d -o nightagent -g nightagent -m 750 /config /share
COPY --from=build /out/nightagent /usr/local/bin/nightagent
COPY --chmod=755 remote/nightagent-ssh docker/nightagent-entrypoint /usr/local/bin/
COPY templates/ /opt/nightagent/templates/
COPY themes/ /opt/nightagent/themes/
COPY docker/nightagent.yaml /opt/nightagent/nightagent.yaml
COPY docker/night-note.txt /opt/nightagent/templates/night-note-ssh.txt
# --chmod would also take the search bit off the folders, so set modes here.
# A setting that keeps its default templates/... path reads it beside the
# configuration. The link brings the files of the image there, also after an update.
RUN chmod -R u=rwX,go=rX /opt/nightagent \
 && ln -s /opt/nightagent/templates /config/templates
# Settings then says that paths are inside the container.
ENV NIGHTAGENT_CONTAINER=docker
USER 10001:10001
WORKDIR /home/nightagent
VOLUME ["/share", "/config"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s \
  CMD wget -q -O /dev/null "http://127.0.0.1:${NIGHTAGENT_SERVER_PORT:-8080}/healthz" || exit 1
ENTRYPOINT ["nightagent-entrypoint"]
CMD ["serve"]
