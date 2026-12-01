FROM node:26.13.1-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
# Version (commit) et date de construction, affichées dans « À propos ».
ARG VERSION=dev
ARG BUILT=
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X kinoria/internal/api.Version=${VERSION} -X kinoria/internal/api.Built=${BUILT}" -o /out/kinoria ./cmd/kinoria

# ffmpeg sert à remuxer à la volée les fichiers que le navigateur ne lit pas (MKV, TS, son AC3…)
# et à transcoder le HEVC en H.264 avec le GPU Intel (VAAPI : pilotes iHD et i965).
FROM alpine:3.24
# apk upgrade : correctifs de sécurité publiés depuis l'image alpine de base (OpenSSL…), sans attendre une nouvelle image.
RUN apk upgrade --no-cache && apk add --no-cache ffmpeg intel-media-driver libva-intel-driver ca-certificates tzdata && adduser -D -H -u 65532 kinoria
COPY --from=build /out/kinoria /kinoria
# Application Kinoria TV (APK signé), servie sans connexion à /kinoria-tv.apk ; dossier vide hors construction GitHub.
COPY dist-tv/ /tv/
USER 65532
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/kinoria"]
