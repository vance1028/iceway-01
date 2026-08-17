# syntax=docker/dockerfile:1.7

# Build stage: compile a static binary for the requested target architecture.
FROM --platform=$BUILDPLATFORM golang:1.26 AS builder
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/arcticexpress ./cmd/server

# Runtime stage: only the compiled binary.
FROM scratch
COPY --from=builder /out/arcticexpress /arcticexpress
EXPOSE 56186
ENTRYPOINT ["/arcticexpress"]
