# Live DevOps Portfolio + Real-Time Infra Dashboard

A production-ready Go web application  expanded into a customizable **Live DevOps Portfolio** and **Real-Time Infrastructure Telemetry Dashboard**.

## Key Features

- **Zero-Dependency Go 1.22+ Backend (`net/http` + `html/template`)**: Compiles into a single static binary with embedded templates, CSS/JS assets, and default portfolio config (`//go:embed`), with optional disk/ConfigMap overrides.
- **Real-Time Infra Dashboard (SSE `/api/v1/stream`)**: Streams live Linux host CPU (`/proc/stat`), load averages (`/proc/loadavg`), memory (`/proc/meminfo`), Go runtime stats (goroutines, heap, GC pauses), rolling HTTP RPS & P95 latency, and an HTTP access log tail.
- **Interactive Probe & Traffic Verification (`POST /api/v1/probe-test`)**: Triggers a bounded burst of internal Go worker probes so visitors can see live telemetry and logs react immediately.
- **Production Observability & Probes**:
  - `GET /healthz` — Kubernetes liveness & startup probe
  - `GET /readyz` — Kubernetes readiness probe (marks `503` while draining on `SIGTERM`)
  - `GET /metrics` (on internal `METRICS_PORT`, default `9090`) — Prometheus text exposition endpoint (`0.0.4`), isolated from public Ingress traffic
  - `GET /api/v1/telemetry` & `GET /api/v1/portfolio` — JSON APIs
- **Production Hardening**:
  - Structured `slog` JSON logging with `X-Request-ID` correlation, strict CSP & HSTS headers, panic recovery, bounded SSE client capacity, and per-IP/global rate limiting on `POST /api/v1/probe-test`
  - Clean distroless non-root container with built-in `-healthcheck` and `-prestop` flags
  - Kubernetes & Helm readiness: `ServiceAccount`, `PodDisruptionBudget`, `NetworkPolicy`, `HPA`, `startupProbe`, `topologySpreadConstraints`, `podAntiAffinity`, ConfigMap checksum rollout, and optional `ServiceMonitor`
  - GitHub Actions CI/CD: `gofmt`, `go vet`, `-race` tests, `govulncheck`, `helm lint`, `kubeconform`, Trivy image CVE scan, and multi-arch GHCR push with SBOM & provenance

## Project Structure

```text
devops-portfolio-dashboard/
├── main.go                       # Entrypoint + //go:embed assets + graceful shutdown
├── go.mod                        # Pure Go stdlib module
├── config/
│   └── portfolio.json            # Edit this file to customize your portfolio & cluster cards
├── internal/
│   ├── config/                   # Env + JSON config loader & validation + tests
│   ├── telemetry/                # /proc + runtime collector, SSE hub, Prometheus formatter + tests
│   ├── middleware/               # Security headers, panic recovery, slog request logging
│   └── handlers/                 # SSR home, health probes, SSE stream, JSON APIs + tests
├── templates/
│   └── home.html                 # Server-rendered DevOps portfolio + infra dashboard
├── static/
│   ├── css/style.css             # Dark/light responsive observability UI
│   ├── js/app.js                 # EventSource SSE client, SVG trend chart, modals, skill filters
│   └── favicon.svg
├── k8s/                          # Deployment, Service, Ingress (SSE-ready), ConfigMap, HPA
├── helm/devops-portfolio/        # Parameterized Helm chart
├── .github/workflows/ci-cd.yaml  # Go test/vet, Helm lint, Docker build & GHCR push
├── Dockerfile                    # Multi-stage static Go build -> distroless nonroot
├── docker-compose.yml            # Local containerized run
└── Makefile                      # Common dev, test, build, and deploy commands
```

## Quick Start

### 1. Customize Your Portfolio
Edit [`config/portfolio.json`](config/portfolio.json) with your name, bio, skills, projects, experience, certifications, and cluster topology cards.

### 2. Run Locally with Go
```bash
# Development mode (hot-reads templates/ and static/ from disk)
APP_ENV=development go run main.go

# Or standard run
go run main.go
```
Visit `http://localhost:8080`.

### 3. Run Tests
```bash
go vet ./...
go test -v -race -cover ./...
```

### 4. Run with Docker / Compose
```bash
docker compose up --build
```

### 5. Deploy to Kubernetes / Helm
Update `portfolio.example.com` in `k8s/ingress.yaml` or `helm/devops-portfolio/values.yaml` (and enable cert-manager / TLS secret for your domain):
```bash
# Raw manifests (with Kustomize)
kubectl apply -k k8s/

# Or Helm
helm upgrade --install devops-portfolio ./helm/devops-portfolio \
  --set image.repository=ghcr.io/daksh-dhawan-an/devops-practice \
  --set image.tag=latest \
  --set ingress.enabled=true
```

### 6. Deploy to AWS (EC2 + Docker Compose + Caddy + ECR/SSM)
The [`infra/terraform/`](infra/terraform/) stack provisions a VPC, Elastic IP, free-tier `t3.micro` Ubuntu 24.04 EC2 instance in `ap-southeast-2`, Amazon ECR repository, SSM Session Manager access (no SSH port exposed), Caddy reverse proxy (SSE-ready, auto-HTTPS when `domain_name` is set), and a GitHub OIDC deploy role.

1. Configure valid AWS credentials (`aws configure` or `aws sso login`) and verify with `aws sts get-caller-identity`.
2. Provision infrastructure:
   ```bash
   cd infra/terraform
   cp terraform.tfvars.example terraform.tfvars
   terraform init
   terraform apply
   ```
3. Enable automatic CD from GitHub Actions ([`.github/workflows/deploy-aws.yaml`](.github/workflows/deploy-aws.yaml)) by adding the Terraform output `aws_deploy_role_arn` as a GitHub Repository Variable named **`AWS_DEPLOY_ROLE_ARN`** (`Settings -> Secrets and variables -> Actions -> Variables`). Optional variables: `AWS_REGION` (`ap-southeast-2`), `AWS_ECR_REPOSITORY` (`devops-portfolio`).
4. Future pushes to `master` (once `CI/CD Pipeline` passes) will automatically build and push to ECR and roll out zero-SSH updates via AWS SSM.

## Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `PORT` | `8080` | Public HTTP listen port |
| `METRICS_PORT` | `9090` | Internal Prometheus `/metrics` listen port (set equal to `PORT` or empty to serve on main port) |
| `APP_ENV` | `production` | `development` uses disk assets & text logs; `production` uses embedded assets & JSON logs |
| `APP_VERSION` | `1.0.0` | Exposed in `/healthz`, `/metrics`, and UI footer |
| `GIT_COMMIT` | `dev` | Commit SHA metadata |
| `PORTFOLIO_CONFIG_PATH` | `""` | Path to external `portfolio.json` (e.g., mounted K8s ConfigMap) |
| `TELEMETRY_INTERVAL_MS` | `1500` | SSE telemetry broadcast interval (min `500`) |
| `MAX_SSE_CLIENTS` | `100` | Maximum concurrent SSE subscribers before returning `503` |
| `PROBE_RATE_LIMIT_PER_MIN` | `12` | Per-IP requests/min limit for `POST /api/v1/probe-test` |
| `SHUTDOWN_TIMEOUT_SEC` | `10` | Graceful HTTP server shutdown timeout in seconds |
| `ENABLE_PROBE_TEST` | `false` (`true` in dev) | Enables `POST /api/v1/probe-test` interactive burst button |
