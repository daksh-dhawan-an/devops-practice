# Stage 1: Build static Go binary
FROM golang:1.22-bookworm AS builder

WORKDIR /src

COPY go.mod ./
RUN go mod download

COPY . .

ARG TARGETOS=linux
ARG TARGETARCH=amd64

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/devops-portfolio .

# Stage 2: Minimal distroless non-root runtime
FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app

COPY --from=builder /out/devops-portfolio /app/devops-portfolio
COPY --from=builder /src/config/portfolio.json /app/config/portfolio.json

ENV PORT=8080 \
    APP_ENV=production \
    PORTFOLIO_CONFIG_PATH=/app/config/portfolio.json

EXPOSE 8080

USER nonroot:nonroot

ENTRYPOINT ["/app/devops-portfolio"]
