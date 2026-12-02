# --- build ---
# Build on the runner's native platform and cross-compile for the target,
# which is much faster than emulating arm64.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/watcharr .

# --- run ---
# distroless/static has CA certificates (needed for plex.tv HTTPS) and nothing else.
FROM gcr.io/distroless/static-debian12
COPY --from=build /out/watcharr /watcharr
ENV DATA_DIR=/data
VOLUME /data
ENTRYPOINT ["/watcharr"]
