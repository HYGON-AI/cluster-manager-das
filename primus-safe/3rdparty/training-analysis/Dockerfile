FROM golang:1.23-bookworm AS go-builder
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY parser ./parser
RUN go test ./...
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/training-analysis ./cmd/training-analysis

FROM python:3.11-slim-bookworm
RUN useradd --uid 65532 --create-home --shell /usr/sbin/nologin training-analysis
WORKDIR /app
COPY --from=go-builder /out/training-analysis /app/training-analysis
COPY parser /app/parser
RUN python3 -c 'from pathlib import Path; b=Path("/app/training-analysis").read_bytes(); assert b"ray-submitter-log-hang" in b and b"raySubmitterHang" in b, "RayJob Hang capability missing from build"'
RUN chmod 0555 /app/training-analysis /app/parser/worker.py && \
    chown -R 65532:65532 /app
USER 65532:65532
ENTRYPOINT ["/app/training-analysis"]
