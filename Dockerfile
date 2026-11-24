# syntax=docker/dockerfile:1
FROM golang:1.25-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/billzero ./cmd/billzero

FROM alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -H billzero
WORKDIR /data
COPY --from=builder /out/billzero /usr/local/bin/billzero
COPY --from=builder /src/plugins /etc/billzero/plugins

USER billzero
EXPOSE 8080
ENTRYPOINT ["billzero"]
CMD ["serve", "--addr", "0.0.0.0:8080", "--db", "/data/billzero.db", "--plugins", "/etc/billzero/plugins"]
