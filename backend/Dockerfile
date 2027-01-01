# Backend image for linux/amd64, with Stockfish. Build and run: see docs/deploy-k0s.md
#
# Every stage except the last runs on the build machine, so it also builds quickly on an
# ARM Mac.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server \
 && mkdir /out/data

# 16.1 and not the newest version: 17.1 and 18 need 30-130 MB more memory and are not
# better opponents for a child. The sse41-popcnt build runs on every x86 server CPU.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS stockfish
ENV SF_VERSION=sf_16.1 \
    SF_BUILD=stockfish-ubuntu-x86-64-sse41-popcnt \
    SF_SHA256=93fed931eb01d84f52703bd9c8d3d69630c3aa3cd8b3e2d2fa90240d4628ad2e
RUN wget -qO /tmp/sf.tar "https://github.com/official-stockfish/Stockfish/releases/download/$SF_VERSION/$SF_BUILD.tar" \
 && echo "$SF_SHA256  /tmp/sf.tar" | sha256sum -c - \
 && mkdir -p /tmp/sf /out \
 && tar -xf /tmp/sf.tar -C /tmp/sf \
 && install -m 755 "/tmp/sf/stockfish/$SF_BUILD" /out/stockfish \
 && install -m 644 /tmp/sf/stockfish/Copying.txt /out/stockfish-LICENSE.txt

# Stockfish needs glibc and libstdc++. There is no shell in this image; it runs as uid 65532.
FROM --platform=linux/amd64 gcr.io/distroless/cc-debian12:nonroot
COPY --from=stockfish /out/stockfish /usr/local/bin/stockfish
COPY --from=stockfish /out/stockfish-LICENSE.txt /usr/share/doc/stockfish/Copying.txt
COPY --from=build /out/server /usr/local/bin/server
COPY --from=build --chown=65532:65532 /out/data /data
ENV PORT=8080 DATA_DIR=/data ENGINE=/usr/local/bin/stockfish GOMEMLIMIT=48MiB
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/server"]
