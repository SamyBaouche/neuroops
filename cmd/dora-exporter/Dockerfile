# Build context: repository root. docker build -f cmd/dora-exporter/Dockerfile .
ARG BASE_IMAGE=golang:1.26
FROM ${BASE_IMAGE} AS builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /workspace
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -trimpath -o dora-exporter ./cmd/dora-exporter

FROM gcr.io/distroless/static:nonroot
COPY --from=builder /workspace/dora-exporter /dora-exporter
USER 65532:65532
EXPOSE 9101
ENTRYPOINT ["/dora-exporter"]
