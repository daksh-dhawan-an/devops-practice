# Stage 1: Build static Go binary
FROM --platform=$BUILDPLATFORM golang:1.24-bookworm AS builder

WORKDIR /src

COPY go.mod ./
RUN go mod download

COPY . .

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG APP_VERSION=1.0.0
ARG GIT_COMMIT=dev

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
    -ldflags="-s -w -X main.buildVersion=${APP_VERSION} -X main.buildCommit=${GIT_COMMIT}" \
    -o /out/devops-portfolio .

# Stage 2: Minimal distroless non-root runtime
FROM gcr.io/distroless/static-debian12:nonroot

ARG APP_VERSION=1.0.0
ARG GIT_COMMIT=dev

LABEL org.opencontainers.image.title="devops-portfolio-dashboard" \
      org.opencontainers.image.description="Production DevOps Portfolio and Real-Time Telemetry Dashboard" \
      org.opencontainers.image.version="${APP_VERSION}" \
      org.opencontainers.image.revision="${GIT_COMMIT}"

WORKDIR /app

COPY --from=builder /out/devops-portfolio /app/devops-portfolio
COPY --from=builder /src/config/portfolio.json /app/config/portfolio.json

ENV PORT=8080 \
    METRICS_PORT=9090 \
    APP_ENV=production \
    APP_VERSION=${APP_VERSION} \
    GIT_COMMIT=${GIT_COMMIT} \
    PORTFOLIO_CONFIG_PATH=/app/config/portfolio.json \
    ENABLE_PROBE_TEST=false

EXPOSE 8080 9090

USER nonroot:nonroot

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD ["/app/devops-portfolio", "-healthcheck"]

ENTRYPOINT ["/app/devops-portfolio"]
