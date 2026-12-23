FROM golang:1.26-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY *.go ./

RUN CGO_ENABLED=0 go build -trimpath -o neuroops .

# Distroless: no shell, no package manager, nothing for Trivy to flag
# (alpine:latest brought OS packages with fixable CVEs).
FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app

COPY --from=builder /app/neuroops .

EXPOSE 8080
USER 65532:65532

ENTRYPOINT ["/app/neuroops"]
