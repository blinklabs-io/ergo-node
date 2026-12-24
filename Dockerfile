FROM ghcr.io/blinklabs-io/go:1.27.5-1 AS build

WORKDIR /code
COPY go.* ./
RUN go mod download
COPY . .
RUN make build

FROM cgr.dev/chainguard/glibc-dynamic AS ergo-node
COPY --from=build /code/ergo-node /bin/
USER nonroot:nonroot
ENTRYPOINT ["ergo-node"]
