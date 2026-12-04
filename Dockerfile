FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
    -o /out/fronius-exporter ./cmd/fronius-exporter

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.source="https://github.com/towolf/fronius-exporter"
LABEL org.opencontainers.image.description="Prometheus exporter for Fronius Symo GEN24 Plus inverters (Modbus TCP + Solar API v1)"
COPY --from=builder /out/fronius-exporter /usr/local/bin/fronius-exporter
EXPOSE 9184
ENTRYPOINT ["/usr/local/bin/fronius-exporter"]
