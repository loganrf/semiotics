# syntax=docker/dockerfile:1
# The image of spec section 16.1: no shell, no package manager, user 65532.

FROM --platform=$BUILDPLATFORM golang:1.26 AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath \
    -ldflags "-s -w -X github.com/loganrf/semiotics/internal/version.Version=${VERSION}" \
    -o /out/semiotics ./cmd/semiotics
# A new named volume gets the owner of this folder (OPS-2).
RUN mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.source="https://github.com/loganrf/semiotics" \
      org.opencontainers.image.description="Publish a Git repository of Markdown and Obsidian notes as a web site" \
      org.opencontainers.image.licenses="MIT"
COPY --from=build /out/semiotics /usr/local/bin/semiotics
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
# A soft memory limit keeps the peak memory of a large build below 1 GiB
# (spec section 18.1). Change it with -e GOMEMLIMIT=<value>.
ENV GOMEMLIMIT=768MiB
VOLUME ["/data"]
# 8080: HTTP. 8443: HTTPS, only in TLS mode acme.
EXPOSE 8080 8443
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["/usr/local/bin/semiotics", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/semiotics"]
CMD ["serve"]
