FROM golang:1.25-bookworm AS compiler
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -trimpath -o /manager .

FROM debian:bookworm-slim AS build
RUN apt-get update && apt-get install -y --no-install-recommends cryptsetup-bin dmsetup qemu-utils curl ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=compiler /manager /manager
USER 65532
ENTRYPOINT ["/manager"]

FROM compiler AS test
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go test ./...
