# m9m Deployment Guide

Deploy **m9m — the n8n alternative without the bugs** — with one click. Drop-in n8n alternative in Go: 1.3–2.4× faster workflow execution in our [performance report](../docs/performance-report.md), lower memory, deterministic execution, no Node.js required.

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

## Helm Chart (Coming Soon)

```bash
helm repo add m9m https://charts.m9m.io
helm install m9m m9m/m9m
```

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
