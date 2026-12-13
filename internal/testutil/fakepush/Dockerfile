FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -o /out/fakepush ./internal/testutil/fakepush

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/fakepush /fakepush
EXPOSE 8091
ENTRYPOINT ["/fakepush"]
