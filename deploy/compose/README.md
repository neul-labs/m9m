# m9m with Docker Compose

A single-host production stack:

| service    | image                              | role |
|------------|------------------------------------|------|
| `caddy`    | `caddy:2-alpine`                   | TLS termination (automatic certificates), the only service with published ports (80/443) |
| `m9m`      | `ghcr.io/neul-labs/m9m`            | `m9m serve` on :8080 (UI, API, webhooks), metrics on :9090 |
| `postgres` | `postgres:16-alpine`               | workflow and execution storage (`M9M_DB_POSTGRES_URL`) |
| `lmstore`  | `ghcr.io/goodput-dev/lmstore`      | trace store; m9m exports OTLP/gRPC to `lmstore:4317` (OTLP/HTTP on 4318) |

## Start

```bash
cd deploy/compose
cp .env.example .env
# set M9M_DOMAIN, ACME_EMAIL and the four secrets:
for k in POSTGRES_PASSWORD M9M_JWT_SECRET N8N_ENCRYPTION_KEY LMSTORE_INGEST_KEY; do
  sed -i "s|^$k=.*|$k=$(openssl rand -hex 32)|" .env
done
docker compose config -q   # validate
docker compose up -d
docker compose ps
```

Point the DNS record for `M9M_DOMAIN` at the host before starting; Caddy
requests the certificate on first start. Then open `https://$M9M_DOMAIN`.

## Sign-in

`M9M_AUTH_MODE` follows the Neul deployment contract:

- `oidc` (default): tokens from `M9M_OIDC_ISSUER` (Neul login at
  `https://api.neullabs.com`, or Okta, Entra, ...) with audience
  `M9M_OIDC_AUDIENCE`; the tenant is read from claim `M9M_OIDC_TENANT_CLAIM`.
- `apiKey`: `Authorization: Bearer nk_...` keys only.
- `none`: not allowed here, since m9m listens on 0.0.0.0 inside the container.

`M9M_ADMIN_EMAIL` / `M9M_ADMIN_PASSWORD` create a local first admin at startup.

## Tracing

m9m exports spans with the standard OTel variables. The defaults send them to
the bundled LMStore with `authorization=Bearer $LMSTORE_INGEST_KEY`. To use a
shared LMStore, set `OTEL_EXPORTER_OTLP_ENDPOINT` in `.env` and remove the
`lmstore` service (and `m9m.depends_on.lmstore`). LMStore's UI is at
`http://lmstore:8080/ui/` on the internal network; uncomment the
`LMSTORE_DOMAIN` block in the `Caddyfile` to expose it.

## Operations

- Backups: `docker compose exec postgres pg_dump -U m9m m9m > m9m.sql`
- Upgrade: bump `M9M_VERSION`, then `docker compose pull && docker compose up -d`
- Logs: `docker compose logs -f m9m`
- Offline hosts: set `NEUL_OFFLINE=1` and use the air-gapped bundle
  (`deploy/airgap`) to load images.
