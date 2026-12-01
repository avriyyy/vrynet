# syntax=docker/dockerfile:1
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Vendored deps: build tanpa akses network ke Go proxy.
RUN CGO_ENABLED=0 go build -trimpath -mod=vendor -ldflags="-s -w" -o /vrynet .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata wget && adduser -D -H app
USER app
COPY --from=build /vrynet /vrynet
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/vrynet"]
