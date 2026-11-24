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

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/bingarr /bingarr
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/bingarr"]
