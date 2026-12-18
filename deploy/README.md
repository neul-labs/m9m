# m9m Deployment Guide

Deploy **m9m — the n8n alternative without the bugs** — with one click. Drop-in n8n alternative in Go: 1.3–2.4× faster workflow execution in our [performance report](../docs/performance-report.md), lower memory, deterministic execution, no Node.js required.

## What is in this directory

`deploy/` has the same shape as the other Neul runtimes (agentmatic, onto), so a
team that has deployed one can deploy them all.

```
deploy/
  compose/          Production Docker Compose: m9m + Postgres + Caddy (TLS) + LMStore
  helm/m9m/         Helm chart (values follow the Neul deployment contract)
  terraform/
    aws/            VPC + EKS + RDS PostgreSQL, installs the chart
    gcp/            VPC + GKE Autopilot + Cloud SQL, installs the chart
    azure/          VNet + AKS + PostgreSQL Flexible Server, installs the chart
  airgap/           `make airgap-bundle` and install.sh for offline clusters
  fly.toml, render.yaml, railway.json, kubernetes.yaml   one-click / plain manifests
```

| target | start here |
|---|---|
| one VM with a domain | [`compose/README.md`](compose/README.md) |
| an existing Kubernetes cluster | `helm install m9m deploy/helm/m9m --set postgres.bundled=true` |
| a new cloud account | [`terraform/README.md`](terraform/README.md) |
| no internet access | `make airgap-bundle` (below) |
| a PaaS | Railway, Fly.io, Render (below) |

## Before you deploy: sign-in

`m9m serve` listens on `127.0.0.1` and requires sign-in by default. The
manifests here pass `--host 0.0.0.0` so the platform can reach the container,
and keep sign-in on. For every deployment:

- Set `M9M_ADMIN_EMAIL` and `M9M_ADMIN_PASSWORD` (or `M9M_ADMIN_PASSWORD_FILE`)
  so the first admin is created at startup and sign-up is never open to the
  internet. Without them, the first person to sign up becomes the admin.
- Set `M9M_JWT_SECRET` (or `M9M_JWT_SECRET_FILE`), at least 32 characters,
  e.g. `openssl rand -hex 32`. It is required when several replicas serve the
  same users; with a single instance m9m can instead generate one into its
  data directory (`/app/data` in the image) on first start.
- Use API keys for scripts and the MCP server; see
  [API Authentication](../documentation/docs/api/authentication.md).

On Railway, set these variables in the service settings; the Fly.io and Render
files explain where to set them.

## One-Click Deploy

### Railway
[![Deploy on Railway](https://railway.app/button.svg)](https://railway.app/template/m9m)

```bash
railway login
railway init
railway up
```

### Fly.io
[![Deploy on Fly.io](https://fly.io/button.svg)](https://fly.io/docs/speedrun/)

```bash
fly auth login
fly launch
fly deploy
```

### Render
[![Deploy to Render](https://render.com/images/deploy-to-render-button.svg)](https://render.com/deploy)

Connect your GitHub repo and Render will automatically deploy.

### DigitalOcean
[![Deploy to DO](https://www.deploytodo.com/do-btn-blue.svg)](https://cloud.digitalocean.com/apps/new)

Use the App Platform with our Dockerfile.

## Docker

```bash
# Pull and run (the image listens on 0.0.0.0 inside the container; sign-in required)
docker pull ghcr.io/neul-labs/m9m:latest
docker run -d -p 8080:8080 -v m9m-data:/app/data \
  -e M9M_ADMIN_EMAIL=admin@example.com \
  -e M9M_ADMIN_PASSWORD='<a strong password>' \
  ghcr.io/neul-labs/m9m:latest
```

## Kubernetes

```bash
# Apply manifests
kubectl apply -f deploy/kubernetes.yaml

# Check status
kubectl get pods -n m9m
kubectl get svc -n m9m
```

## Docker Compose (single host, TLS)

```bash
cd deploy/compose && cp .env.example .env   # set the domain and secrets
docker compose up -d
```

Caddy gets certificates automatically. m9m stores data in Postgres and sends
traces to the LMStore sidecar over OTLP (`OTEL_EXPORTER_OTLP_ENDPOINT`). See
[compose/README.md](compose/README.md).

## Helm

```bash
# trial: bundled Postgres, port-forward to reach it
helm install m9m deploy/helm/m9m --set postgres.bundled=true

# production: managed Postgres, ingress, autoscaling, traces to LMStore
kubectl create secret generic m9m-db --from-literal=url='postgres://...?sslmode=require'
kubectl create secret generic m9m-otel --from-literal=headers='authorization=Bearer <ingest key>'
helm install m9m deploy/helm/m9m \
  --set postgres.existingSecret=m9m-db \
  --set ingress.enabled=true,ingress.className=nginx,ingress.host=m9m.example.com \
  --set hpa.enabled=true \
  --set otel.endpoint=http://lmstore.observability:4317,otel.headersSecret=m9m-otel
```

The values every Neul chart exposes:

| value | maps to |
|---|---|
| `image.{registry,repository,tag}` | container image |
| `airgap.imageRegistry` | replaces `image.registry` (and the bundled Postgres registry) when set |
| `auth.mode` (`oidc`, `apiKey`; `none` is refused) | `M9M_AUTH_MODE` |
| `auth.oidc.{issuer,audience,tenantClaim}` | `M9M_OIDC_ISSUER`, `M9M_OIDC_AUDIENCE`, `M9M_OIDC_TENANT_CLAIM` |
| `auth.apiKeys.existingSecret` (key `api-keys`: newline-separated `name:sha256hex[:role]`) | `M9M_API_KEYS_FILE` |
| `auth.introspection.existingSecret` (key `token`) | `NEUL_INTROSPECT_TOKEN_FILE`: accept `nk_` org keys via the issuer's `/v1/keys/introspect` |
| `postgres.existingSecret` (key `url`) / `postgres.bundled` | `M9M_DB_POSTGRES_URL_FILE`; otherwise SQLite on an emptyDir |
| `otel.endpoint` / `otel.headersSecret` (key `headers`) | `OTEL_EXPORTER_OTLP_ENDPOINT` / `OTEL_EXPORTER_OTLP_HEADERS` |
| `ingress`, `hpa.{enabled,minReplicas,maxReplicas}`, `serviceMonitor` | Ingress, HPA (CPU), ServiceMonitor (metrics port 9090). `autoscaling.*` is a deprecated alias of `hpa.*`. |
| `license.existingSecret` (key `license.jwt`) | `M9M_LICENSE_FILE` (read and reported, not enforced yet) |

Chart-specific settings live under `m9m:`. The JWT and credential encryption
keys are generated into a Secret that is kept across upgrades, or you can
supply them with `m9m.existingSecret`. Probes use `/health` (liveness) and
`/ready` (readiness).

## Terraform (AWS, GCP, Azure)

`deploy/terraform/{aws,gcp,azure}` each create a cluster and a managed
Postgres, then install the chart through the Helm provider. They are
skeletons; see [terraform/README.md](terraform/README.md).

## Air-gapped

```bash
make airgap-bundle            # -> deploy/airgap/dist/m9m-airgap-<version>.tar.gz
make airgap-bundle DRY_RUN=1  # everything except docker pull/save
```

The bundle holds `images/*.tar` (m9m, LMStore, Postgres), `charts/*.tgz`,
`install.sh` and `values-airgap.yaml`. On the offline side:

```bash
tar xzf m9m-airgap-<version>.tar.gz && cd m9m-airgap-<version>
./install.sh --registry registry.internal:5000 \
  --oidc-issuer https://login.internal --license ./LICENSE-KEY
```

`install.sh` pushes the images to your registry, then runs `helm upgrade
--install` with `image.registry` pointing at it and `NEUL_OFFLINE=1`, which
turns off update checks, telemetry and every call to `*.neullabs.com`. The
licence key is supplied separately. Each tagged release attaches the bundle.

## Environment Variables

| Variable | Description | Default |
|----------|-------------|---------|
| `M9M_LOG_LEVEL` | Log level (debug/info/warn/error) | `info` |
| `M9M_JWT_SECRET` | Secret that signs sign-in tokens (min. 32 chars) | generated into the data directory |
| `M9M_ADMIN_EMAIL` / `M9M_ADMIN_PASSWORD` | First admin, created at startup if no user exists | - |
| `M9M_DB_TYPE` | Database type (sqlite/postgres/badger) | `sqlite` |
| `M9M_DB_POSTGRES_URL` | PostgreSQL connection URL | - |
| `M9M_QUEUE_TYPE` | Queue type (memory/redis/rabbitmq) | `memory` |
| `M9M_QUEUE_URL` | Queue connection URL | - |
| `M9M_COPILOT_PROVIDER` | AI provider (openai/anthropic/ollama) | - |
| `M9M_COPILOT_API_KEY` | AI API key | - |
| `M9M_COPILOT_MODEL` | AI model name | `gpt-4` |
| `M9M_AUTH_MODE` | `oidc`, `apiKey` or `none` (loopback only) | - |
| `M9M_OIDC_ISSUER` / `M9M_OIDC_AUDIENCE` / `M9M_OIDC_TENANT_CLAIM` | OIDC issuer, audience and tenant claim | - / - / `org` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` / `OTEL_EXPORTER_OTLP_HEADERS` | Trace export to LMStore (off when unset) | - |
| `NEUL_OFFLINE` | `1` disables update checks, telemetry and calls to `*.neullabs.com` | - |

The listen address and port are set with `m9m serve --host` (default `127.0.0.1`) and `--port` (default `8080`).

`N8N_ENCRYPTION_KEY`, `M9M_DB_POSTGRES_URL`, `M9M_JWT_SECRET` and `M9M_ADMIN_PASSWORD` can also be read from a mounted file (`<NAME>_FILE`), see [Secrets from files](../docs/deployment/production.md#secrets-from-files).

## Architecture

```
┌─────────────────────────────────────────────────────────┐
│                    Load Balancer                         │
└─────────────────────────────────────────────────────────┘
                          │
          ┌───────────────┼───────────────┐
          ▼               ▼               ▼
    ┌──────────┐    ┌──────────┐    ┌──────────┐
    │ Control  │    │ Control  │    │ Control  │
    │  Plane   │    │  Plane   │    │  Plane   │
    └──────────┘    └──────────┘    └──────────┘
          │               │               │
          └───────────────┼───────────────┘
                          │
          ┌───────────────┼───────────────┐
          ▼               ▼               ▼
    ┌──────────┐    ┌──────────┐    ┌──────────┐
    │  Worker  │    │  Worker  │    │  Worker  │
    └──────────┘    └──────────┘    └──────────┘
          │               │               │
          └───────────────┼───────────────┘
                          │
                    ┌─────┴─────┐
                    │ PostgreSQL│
                    │   Redis   │
                    └───────────┘
```

## Production Checklist

- [ ] Use PostgreSQL for storage
- [ ] Enable Redis for queue/caching
- [ ] Configure SSL/TLS
- [ ] Set up monitoring (Prometheus/Grafana)
- [ ] Enable audit logging
- [ ] Configure backups
- [ ] Set resource limits
- [ ] Enable horizontal scaling

## Support

- Documentation: https://docs.m9m.io
- GitHub Issues: https://github.com/neul-labs/m9m/issues
- Discord: https://discord.gg/m9m
