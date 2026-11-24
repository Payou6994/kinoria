FROM node:22.11.0-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26.0-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/bingarr ./cmd/bingarr

# ffmpeg sert à remuxer à la volée les fichiers que le navigateur ne lit pas (MKV, TS, son AC3…).
FROM alpine:3.20
RUN apk add --no-cache ffmpeg ca-certificates tzdata && adduser -D -H -u 65532 bingarr
COPY --from=build /out/bingarr /bingarr
USER 65532
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/bingarr"]
