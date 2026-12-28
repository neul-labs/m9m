---
title: "serve Command"
description: "Start the m9m server with REST API and optional web UI."
keywords: "m9m CLI, command line, m9m serve, m9m exec, workflow CLI"
---

# serve Command

Start the m9m server with REST API and optional web UI.

## Synopsis

```bash
m9m serve [flags]
```

## Description

The `serve` command starts m9m as a full server, providing:

- REST API for workflow management
- Web UI for visual workflow editing
- Webhook endpoints for triggers
- Scheduled workflow execution
- Job queue for async processing

## Security defaults

- The server listens on `127.0.0.1` only. Pass `--host 0.0.0.0` (or a
  specific address), or set `M9M_HOST`, to accept connections from other machines.
- The API requires sign-in. The first account you create becomes the admin
  and closes sign-up; after that an admin adds users. To create the admin
  without opening sign-up at all, set `M9M_ADMIN_EMAIL` and
  `M9M_ADMIN_PASSWORD` (or `M9M_ADMIN_PASSWORD_FILE`) before the first start.
- Session tokens are signed with `M9M_JWT_SECRET` or the file named by
  `M9M_JWT_SECRET_FILE`. Without either, the server generates a secret on
  first start and saves it as `jwt_secret` in the data directory (mode `0600`).
- `--no-auth` turns sign-in off, and is refused unless `--host` is a loopback
  address.

See [API Authentication](../api/authentication.md) for tokens, API keys and
user management.

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--port` | `8080` | Server port |
| `--host` | `127.0.0.1` | Address to listen on; use `0.0.0.0` for all interfaces |
| `--no-auth` | `false` | Disable sign-in; only allowed on a loopback `--host` |
| `--db` | `~/.m9m/data/m9m.db` | SQLite database path |
| `--postgres` | - | PostgreSQL connection URL |
| `--queue` | `sqlite` | Queue type (memory, sqlite) |
| `--queue-db` | `~/.m9m/data/queue.db` | Queue SQLite database path |
| `--workers` | `4` | Number of worker threads |
| `--metrics-port` | `0` | Metrics port (0 = disabled); listens on `--host` |
| `--dev` | `false` | Enable development mode |

### Environment variables

Without `--port` and `--host`, the server reads these variables. A flag always
wins, and an invalid port stops the server with an error.

| Flag | Variable | n8n alias, used when the first is not set |
|------|----------|-------------------------------------------|
| `--port` | `M9M_PORT` | `N8N_PORT` |
| `--host` | `M9M_HOST` | `N8N_HOST` |

See [Environment Variables](../configuration/environment.md) for the rest.

## Examples

### Basic Usage

```bash
# Start with defaults (127.0.0.1:8080, sign-in required)
m9m serve

# Custom port
m9m serve --port 3000

# Accept connections from other machines (sign-in still required)
m9m serve --host 0.0.0.0

# Local experiments without sign-in (loopback only)
m9m serve --no-auth
```

### Database Configuration

```bash
# Custom SQLite path
m9m serve --db /data/m9m.db

# Use PostgreSQL
m9m serve --postgres "postgres://user:pass@localhost:5432/m9m"
```

### Queue Configuration

```bash
# SQLite queue (persistent, default)
m9m serve --queue sqlite --queue-db /data/queue.db

# Memory queue (faster, no persistence)
m9m serve --queue memory

# More workers for high throughput
m9m serve --workers 8
```

### Development Mode

```bash
# Enable dev mode (permissive CORS, hot reload)
m9m serve --dev
```

### Production Setup

```bash
# Full production configuration
export M9M_JWT_SECRET_FILE=/run/secrets/m9m_jwt_secret
export M9M_ADMIN_EMAIL=admin@example.com
export M9M_ADMIN_PASSWORD_FILE=/run/secrets/m9m_admin_password
m9m serve \
  --host 0.0.0.0 \
  --port 8080 \
  --postgres "postgres://m9m:secret@db:5432/m9m?sslmode=require" \
  --queue sqlite \
  --queue-db /data/queue.db \
  --workers 8 \
  --metrics-port 9090
```

## Endpoints

Once running, the server provides:

| Endpoint | Description |
|----------|-------------|
| `http://host:port/` | Web UI |
| `http://host:port/api/v1` | REST API (sign-in required) |
| `http://host:port/health` | Health check |
| `http://host:port/webhook/*` | Webhook triggers |
| `http://host:metrics-port/metrics` | Prometheus metrics (with `--metrics-port`) |

## Output

```
[m9m] Starting m9m server v1.0.0
[m9m] Using SQLite storage: /home/user/.m9m/data/m9m.db
[m9m] Authentication enabled (JWT secret: /home/user/.m9m/data/jwt_secret (generated))
[m9m] Using SQLite job queue: /home/user/.m9m/data/queue.db
[m9m] Started 4 workers for job processing
[m9m] Web UI enabled (embedded: true)
[m9m] Server listening on http://127.0.0.1:8080
[m9m] Web UI: http://127.0.0.1:8080
[m9m] API: http://127.0.0.1:8080/api/v1
[m9m] Health: http://127.0.0.1:8080/health
[m9m] No accounts yet: open http://127.0.0.1:8080 and create one. The first account becomes the admin, and sign-up closes after it.
```

## Graceful Shutdown

The server handles SIGINT and SIGTERM for graceful shutdown:

```bash
# Stop with Ctrl+C
^C
[m9m] Shutting down server...
[m9m] Worker pool stopped
[m9m] Server stopped
```

## Health Checks

```bash
# Basic health check
curl http://localhost:8080/health
# {"status":"ok"}

# Readiness check
curl http://localhost:8080/ready
# {"status":"ready"}
```

## Metrics

When `--metrics-port` is set:

```bash
m9m serve --metrics-port 9090

# Access Prometheus metrics
curl http://localhost:9090/metrics
```

## Docker Usage

```bash
# The image's default command is
#   serve --host 0.0.0.0 --db /app/data/m9m.db --queue-db /app/data/queue.db
# so users, data and the generated JWT secret live in the /app/data volume.
docker run -p 8080:8080 \
  -v m9m-data:/app/data \
  -e M9M_ADMIN_EMAIL=admin@example.com \
  -e M9M_ADMIN_PASSWORD=change-me-Str0ng! \
  ghcr.io/neul-labs/m9m:latest
```

## See Also

- [Configuration](../configuration/index.md) - Full configuration options
- [API Reference](../api/index.md) - REST API documentation
- [Deployment](../deployment/index.md) - Production deployment guide
