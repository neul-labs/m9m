---
title: "API Authentication"
description: "How m9m authenticates API requests: sign-in tokens, API keys, and the first admin account."
keywords: "m9m API, REST API, workflow API, authentication, API key, JWT"
---

# API Authentication

`m9m serve` requires authentication for everything under `/api/` except the
endpoints listed in [Public endpoints](#public-endpoints). Requests without
valid credentials get `401 Unauthorized`.

| Method | Use case |
|--------|----------|
| Session token (JWT) | The web UI and interactive use |
| API key | Scripts, CI, the MCP server and other integrations |

## The first account

A new server has no users. The first account becomes the **admin**, and
sign-up closes as soon as it exists. Create it in one of two ways:

- Open the web UI and sign up, or call `POST /api/v1/auth/register`.
- Set `M9M_ADMIN_EMAIL` and `M9M_ADMIN_PASSWORD` (or
  `M9M_ADMIN_PASSWORD_FILE`) before the first start. The server creates the
  admin at startup, so sign-up is never open. Use this for any server that is
  reachable from other machines.

After that, an admin adds people with `POST /api/v1/users` or by invitation.

```bash
# Check whether the first account still has to be created
curl http://localhost:8080/api/v1/auth/status
# {"authEnabled":true,"setupRequired":true}

# Create it (returns a session token as well)
curl -X POST http://localhost:8080/api/v1/auth/register \
  -H "Content-Type: application/json" \
  -d '{"email": "admin@example.com", "password": "Str0ng!Pass"}'
```

Once a user exists, `register` returns `403 Forbidden`.

Passwords need at least 8 characters with upper and lower case letters, a
digit and a symbol.

## Session tokens

```bash
POST /api/v1/auth/login
Content-Type: application/json

{"email": "admin@example.com", "password": "your-password"}
```

```json
{
  "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
  "user": {"id": "user_...", "email": "admin@example.com", "role": "admin", "active": true}
}
```

Send the token in the `Authorization` header:

```bash
curl http://localhost:8080/api/v1/workflows \
  -H "Authorization: Bearer $TOKEN"
```

Tokens last 24 hours. `POST /api/v1/auth/logout` ends the session, and changing
the password ends all of the user's sessions.

### Signing secret

Tokens are signed with a secret the server reads from, in order:

1. `M9M_JWT_SECRET` (at least 32 characters)
2. the file named by `M9M_JWT_SECRET_FILE`
3. `jwt_secret` in the data directory (next to the SQLite database, or
   `~/.m9m/data` with PostgreSQL). If it does not exist, the server generates
   a random secret on first start and saves it there with mode `0600`.

Tokens stay valid across restarts as long as the secret does. When several
replicas serve the same users, give them all the same `M9M_JWT_SECRET`.
Changing the secret signs everyone out.

## API keys

Create a key while signed in. The key is shown once; only a hash is stored.

```bash
curl -X POST http://localhost:8080/api/v1/api-keys \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name": "ci", "expiresAt": "2027-01-01T00:00:00Z"}'
```

```json
{"apiKey": {"id": "apik_...", "name": "ci", "prefix": "3f3_ai8I", "active": true}, "key": "3f3_ai8I..."}
```

Send it in any of these forms:

```bash
curl http://localhost:8080/api/v1/workflows -H "X-API-Key: $API_KEY"
curl http://localhost:8080/api/v1/workflows -H "Authorization: Bearer $API_KEY"
curl http://localhost:8080/api/v1/workflows -H "Authorization: Api-Key $API_KEY"
```

A key acts as the user who created it. `GET /api/v1/api-keys` lists your keys
and `DELETE /api/v1/api-keys/{id}` revokes one.

## Endpoints

| Endpoint | Auth | Description |
|----------|------|-------------|
| `GET /api/v1/auth/status` | public | `authEnabled`, and `setupRequired` while no user exists |
| `POST /api/v1/auth/register` | public | Create the first (admin) account; `403` afterwards |
| `POST /api/v1/auth/login` | public | Get a session token |
| `POST /api/v1/auth/invites/accept` | public | Accept an invitation: `{"token", "password"}` |
| `POST /api/v1/auth/logout` | user | End this session |
| `GET /api/v1/auth/me` | user | Current user |
| `PATCH /api/v1/auth/me` | user | Update name or email |
| `POST /api/v1/auth/change-password` | user | `{"currentPassword", "newPassword"}` |
| `GET /api/v1/users` | admin | List users |
| `POST /api/v1/users` | admin | Create a user: `{"email", "password", "role"}` (`admin`, `member` or `viewer`; default `member`) |
| `GET /api/v1/users/{id}` | admin or self | Get a user |
| `PATCH /api/v1/users/{id}` | admin or self | Update a user; only admins change `role` or `active` |
| `DELETE /api/v1/users/{id}` | admin | Delete a user |
| `POST /api/v1/invites` | admin | Invite a user: `{"email", "role"}`; valid for 7 days, single use |
| `GET /api/v1/api-keys` | user | List your API keys |
| `POST /api/v1/api-keys` | user | Create an API key |
| `DELETE /api/v1/api-keys/{id}` | user | Revoke one of your API keys |

## Public endpoints

These need no credentials:

| Endpoint | Description |
|----------|-------------|
| `GET /health`, `/healthz`, `/ready` | Health checks |
| `/api/v1/auth/status`, `login`, `register`, `invites/accept` | Sign-in and first-account setup |
| `/webhook/*`, `/webhook-test/*`, `/api/v1/webhooks/test/*` | Webhook triggers (use [webhook authentication](../webhooks/authentication.md)) |
| `/`, `/assets/*` | The web UI itself; its API calls are authenticated |

The live-update WebSocket at `/api/v1/push` also accepts a session token as
`?token=`, because browsers cannot set headers on WebSocket connections. API
keys are never accepted in the URL.

## Errors

```json
{"error": true, "message": "Unauthorized: valid authentication required", "code": 401}
```

- `401`: no credentials, or an invalid, expired or logged-out token or key
- `403`: signed in, but the action needs an admin (or sign-up is closed)

## Running without authentication

`m9m serve --no-auth` turns authentication off. It is only allowed when the
server listens on a loopback address (`127.0.0.1`, `::1` or `localhost`, the
default); with any other `--host` the server refuses to start. Use it for local
experiments only.

## See Also

- [serve command](../cli/serve.md) - Flags and defaults
- [Security Configuration](../configuration/security.md) - Security settings
- [Deployment](../deployment/production.md) - Production security
