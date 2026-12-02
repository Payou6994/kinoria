# Image multi-architecture (linux/amd64, linux/arm64) : le front et le binaire Go se construisent sur la machine de
# construction ($BUILDPLATFORM, sans émulation) ; Go compile directement pour l'architecture visée.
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
# Version (commit) et date de construction, affichées dans « À propos ».
ARG VERSION=dev
ARG COMMIT=
ARG BUILT=
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags "-s -w -X kinoria/internal/api.Version=${VERSION} -X kinoria/internal/api.Commit=${COMMIT} -X kinoria/internal/api.Built=${BUILT}" -o /out/kinoria ./cmd/kinoria

# ffmpeg sert à remuxer à la volée les fichiers que le navigateur ne lit pas (MKV, TS, son AC3…)
# et à transcoder le HEVC en H.264 avec le GPU Intel (VAAPI : pilotes iHD et i965, en amd64 seulement : sur arm64,
# pas de GPU Intel, les conversions restent logicielles).
FROM alpine:3.24
# apk upgrade : correctifs de sécurité publiés depuis l'image alpine de base (OpenSSL…), sans attendre une nouvelle image.
RUN apk upgrade --no-cache  && gpu="" && if [ "$(apk --print-arch)" = "x86_64" ]; then gpu="intel-media-driver libva-intel-driver"; fi  && apk add --no-cache ffmpeg $gpu ca-certificates tzdata && adduser -D -H -u 65532 kinoria
COPY --from=build /out/kinoria /kinoria
# Application Kinoria TV (APK signé), servie sans connexion à /kinoria-tv.apk ; dossier vide hors construction GitHub.
COPY dist-tv/ /tv/
USER 65532
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/kinoria"]
