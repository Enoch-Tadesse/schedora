FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -o /out/fakeoidc ./internal/testutil/fakeoidc

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/fakeoidc /fakeoidc
EXPOSE 8090
ENTRYPOINT ["/fakeoidc"]
