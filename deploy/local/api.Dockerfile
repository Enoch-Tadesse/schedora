# The API, the worker, the seed and goose with the migrations in one image.
FROM golang:1.26-alpine AS builder
RUN CGO_ENABLED=0 GOBIN=/out go install github.com/pressly/goose/v3/cmd/goose@v3.30.2
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/api ./cmd/api \
 && CGO_ENABLED=0 go build -o /out/worker ./cmd/worker \
 && CGO_ENABLED=0 go build -o /out/seed ./cmd/seed

FROM alpine:3.22
RUN adduser -D -H schedora
COPY --from=builder /out/ /usr/local/bin/
COPY migrations /migrations
USER schedora
