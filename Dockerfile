# Multi-architecture image (linux/amd64, linux/arm64): the front end and the Go binary are built on the build machine
# ($BUILDPLATFORM, no emulation); Go cross-compiles directly for the target architecture.
FROM --platform=$BUILDPLATFORM node:26.13.1-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
# Version (commit) and build date, shown in « About ».
ARG VERSION=dev
ARG COMMIT=
ARG BUILT=
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags "-s -w -X kinoria/internal/api.Version=${VERSION} -X kinoria/internal/api.Commit=${COMMIT} -X kinoria/internal/api.Built=${BUILT}" -o /out/kinoria ./cmd/kinoria

# ffmpeg remuxes on the fly the files the browser cannot play (MKV, TS, AC3 audio…)
# and transcodes HEVC to H.264 on the Intel GPU (VAAPI: iHD and i965 drivers, amd64 only: on arm64 there is no Intel
# GPU, conversions stay in software).
FROM alpine:3.25
# apk upgrade: security fixes published since the base alpine image (OpenSSL…), without waiting for a new image.
RUN apk upgrade --no-cache  && gpu="" && if [ "$(apk --print-arch)" = "x86_64" ]; then gpu="intel-media-driver libva-intel-driver"; fi  && apk add --no-cache ffmpeg $gpu ca-certificates tzdata && adduser -D -H -u 65532 kinoria
COPY --from=build /out/kinoria /kinoria
# Kinoria TV app (signed APK), served without login at /kinoria-tv.apk; empty folder outside GitHub builds.
COPY dist-tv/ /tv/
USER 65532
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/kinoria"]
