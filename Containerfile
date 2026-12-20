FROM golang:1.27-alpine3.25 AS build

WORKDIR /src
COPY go.mod ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY src/ ./src/
RUN --mount=type=cache,target=/go/pkg/mod \
    CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/pdfrest ./src

FROM alpine:3.25

# CVE-2026-124747 affects all three BusyBox packages in the base image.
RUN apk add --no-cache \
        'busybox>=1.38.0-r12' 'busybox-binsh>=1.38.0-r12' 'ssl_client>=1.38.0-r12' \
        chromium tini ca-certificates ttf-freefont \
    && addgroup -S app && adduser -S app -G app

COPY --from=build /out/pdfrest /usr/local/bin/pdfrest
COPY VERSION /VERSION

EXPOSE 8080

USER app

ENV CHROME_BIN=/usr/bin/chromium
# Chromium 159 on Alpine ARM64 trips seccomp when writing the GPU shader cache.
ENV CHROMIUM_USER_FLAGS=--disable-gpu-shader-disk-cache

ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/pdfrest"]
