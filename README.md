# Audioroom API

Go HTTP API for live audio rooms. It covers accounts and public profiles,
scheduled/live events, LiveKit audio tokens, host moderation, and persisted
in-room chat with WebSocket fan-out.

| | |
|---|---|
| Module | `github.com/anikmahidul9/voiceroom` |
| API base | `http://localhost:8080/v1` (configurable via `ADDR`) |
| API version | `v1` |
| Health version string | `0.0.0.1` |
| Primary datastore | PostgreSQL 16 |
| Realtime media | LiveKit |
| Realtime chat | Gorilla WebSocket + process-local hub |

---

## Contents

- [At a glance](#at-a-glance)
- [Architecture](#architecture)
- [Tech stack](#tech-stack)
- [Quick start](#quick-start)
- [Configuration](#configuration)
- [API conventions](#api-conventions)
- [API reference](#api-reference)
- [End-to-end example](#end-to-end-example)
- [Chat protocol](#chat-protocol)
- [Database schema](#database-schema)
- [Project layout](#project-layout)
- [Operations and hardening checklist](#operations-and-hardening-checklist)
- [Verification](#verification)

---

## At a glance

### Capabilities

| Area | What the service provides |
|---|---|
| Accounts | Register with bcrypt-hashed passwords, login with HS256 JWT (72h), case-insensitive email lookup. |
| Profiles | Display name, unique `@username`, bio, and URL-based avatar; preset avatar catalog from DiceBear. |
| Events | Create public/private rooms, schedule or start immediately, list live/upcoming feeds, start and end rooms. |
| Audio | Issue scoped LiveKit join tokens with role-based publish permission and username/avatar metadata. |
| Membership | Join/leave, active member list, role changes (`host`, `co_host`, `speaker`, `listener`). |
| Moderation | Host-only mute, unmute, mute-all, unmute-all, kick, and room shutdown. |
| Chat | Active-member-only REST history and send, plus live WebSocket broadcast. Messages persist in Postgres. |

### Request boundaries

- **Public:** health, avatar catalog, register, login, chat WebSocket handshake (token still validated).
- **Bearer JWT required:** everything else under `/v1`.
- **Active event member required:** chat read/send and chat WebSocket frames.
- **Host required:** start, end, and moderation endpoints.

---

## Architecture

```mermaid
flowchart LR
    Client[Web client] -->|HTTP :8080/v1| Chi[chi router + middleware]
    Client -->|WS /events/:id/messages/ws| Chi
    Chi --> Auth[JWT auth middleware]
    Chi --> Handlers[cmd/api handlers]
    Handlers --> Store[store.Storage interfaces]
    Store --> DB[(PostgreSQL)]
    Handlers --> Hub[chatHub - in-memory fan-out]
    Hub --> Client
    Handlers --> SDK[LiveKit Server SDK]
    SDK --> LiveKit[(LiveKit SFU)]
```

### Request lifecycle

1. `chi` applies logging, panic recovery, 60s timeout, and CORS.
2. `/v1/auth/*`, `/v1/health`, `/v1/avatars`, and the chat WS route are public.
   The WS route validates the JWT itself because browsers cannot set headers.
3. All other routes pass through `authMiddleware`, which reads
   `Authorization: Bearer <jwt>`, verifies HS256, and puts the user UUID in the
   request context.
4. Handlers call narrow interfaces in `internal/store`; SQL lives only in
   `internal/store`.
5. Side effects are pushed to LiveKit (permissions, participant removal, room
   deletion) or to the in-memory chat hub for room-scoped broadcast.

### Design boundaries

- **Postgres is the source of truth** for users, events, membership, and chat.
- **LiveKit owns media**; this API only issues tokens and issues permission
  commands.
- **Chat fan-out is process-local.** A single API instance is assumed; see the
  hardening checklist for multi-instance deployment.

---

## Tech stack

| Layer | Choice | Why |
|---|---|---|
| HTTP router | `github.com/go-chi/chi/v5` | Small, composable route groups and middleware. |
| CORS | `github.com/go-chi/cors` | Explicit localhost allowlist with credentials. |
| Auth | `golang-jwt/jwt/v5` + `bcrypt` | Stateless HS256 tokens and password hashing. |
| SQL | `database/sql` + `lib/pq` | No ORM; explicit, reviewable queries. |
| IDs | `google/uuid` | UUID primary keys everywhere. |
| Media | `livekit/server-sdk-go/v2` | Room service, participant permissions, access tokens. |
| Chat | `gorilla/websocket` | RFC6455 upgrade and room broadcast. |
| Env | `godotenv` + `internal/env` | `.env` loading with typed fallbacks. |
| Reload | `air` (`.air.toml`) | Rebuilds `bin/main` on Go file changes. |

---

## Quick start

### Prerequisites

- Go `1.27.1` or newer
- Docker + Docker Compose (for the provided Postgres/pgAdmin stack)
- `psql` (or any migration runner that can execute plain `.sql` files)
- Optional: `air` for hot reload

### 1. Start PostgreSQL

```bash
docker compose up -d db
# pgAdmin is also available if you want a UI:
# docker compose up -d db pgadmin   -> http://localhost:5050
```

The compose file provisions:

- Database: `voiceroom`
- User/password: `postgres` / `password`
- Port: `5432`
- Volume: `db_data`

### 2. Create `.env`

`.env` is gitignored. Use this as the local baseline:

```env
ADDR=:8080
DB_ADDR=postgres://postgres:password@localhost:5432/voiceroom?sslmode=disable
DB_MAX_OPEN_CONNS=25
DB_MAX_IDLE_CONNS=25
DB_MAX_IDLE_TIME=15m
ENV=development

JWT_SECRET=replace-with-a-long-random-secret

LIVEKIT_URL=wss://your-project.livekit.cloud
LIVEKIT_API_KEY=your-livekit-api-key
LIVEKIT_API_SECRET=your-livekit-api-secret
```

> `LIVEKIT_*` is required for `POST /events/{id}/join` and moderation. Auth and
> chat work without it.

### 3. Apply migrations

Migrations are plain numbered `up`/`down` SQL files in
`cmd/migrate/migrations`. No migration runner is bundled, so apply the `.up.sql`
files in order:

```bash
for f in cmd/migrate/migrations/*.up.sql; do
  psql "postgres://postgres:password@localhost:5432/voiceroom?sslmode=disable" -f "$f"
done
```

Rollback is the reverse order of the matching `.down.sql` files. Schema
version after all migrations: **6**.

### 4. Run

```bash
go run ./cmd/api
# or, with hot reload:
air
```

```bash
curl http://127.0.0.1:8080/v1/health
# {"status":"ok","env":"development","version":"0.0.0.1"}
```

---

## Configuration

Values are read from `.env` at startup. Defaults below are the code fallbacks;
the repository's local `.env` uses `ADDR=:8080`.

| Variable | Default | Required | Purpose |
|---|---:|:---:|---|
| `ADDR` | `:8000` | no | HTTP listen address. |
| `DB_ADDR` | `postgres://user:password@localhost:5432/dbname?sslmode=disable` | yes in practice | Postgres DSN. |
| `DB_MAX_OPEN_CONNS` | `25` | no | Connection pool ceiling. |
| `DB_MAX_IDLE_CONNS` | `25` | no | Idle connections retained. |
| `DB_MAX_IDLE_TIME` | `15m` | no | Max idle lifetime; parsed with `time.ParseDuration`. |
| `ENV` | `development` | no | Reported by `/health`. |
| `JWT_SECRET` | _(empty)_ | **yes** | HS256 signing key for API JWTs. |
| `LIVEKIT_URL` | _(empty)_ | for audio | `wss://` URL; converted to `https://` for SDK calls. |
| `LIVEKIT_API_KEY` | _(empty)_ | for audio | LiveKit API key. |
| `LIVEKIT_API_SECRET` | _(empty)_ | for audio | LiveKit API secret. |

Runtime limits baked into the service:

| Limit | Value |
|---|---:|
| HTTP middleware timeout | 60s |
| Server read/write timeout | 30s / 30s |
| Server idle timeout | 60s |
| JSON request body | 1 MB, unknown fields rejected |
| API JWT lifetime | 72h |
| LiveKit token lifetime | 3h |
| Chat message body | 1–1000 characters after trimming |
| Chat history `limit` | 1–50, default 50 |
| WebSocket frame read limit | 4096 bytes |
| WebSocket server ping interval | 30s |

CORS allows only `http://localhost:3000` and `http://127.0.0.1:3000` with
credentials enabled.

---

## API conventions

### Envelope

Success responses are wrapped:

```json
{ "data": { "token": "<jwt>" } }
```

Errors use:

```json
{ "error": "invalid credentials" }
```

`GET /v1/health` is the one exception: it returns a plain object, not an
envelope. WebSocket handshake failures use plain-text `http.Error` responses.

### Auth

Send:

```http
Authorization: Bearer <jwt>
```

JWT claims: `sub` is the user UUID, `exp` is a Unix timestamp. Passwords are
never returned.

| Case | Status |
|---|---:|
| Missing or non-`Bearer` header on protected route | `400` with `missing auth header` |
| Invalid, expired, or malformed token | `403` |
| Missing chat WS token | `401` plain text |
| Invalid chat WS token | `401` plain text |

Common application statuses:

| Status | Meaning |
|---:|---|
| `400` | Malformed JSON, unknown field, invalid UUID, or failed validation. |
| `403` | Invalid/expired JWT, non-host on host-only action, or non-member on chat. |
| `404` | Requested user/event does not exist. |
| `409` | Username or email already registered. |
| `500` | Unexpected store/server failure; details are logged server-side. |

### JSON strictness

`readJSON` sets `DisallowUnknownFields`. Payload keys must match exactly:

- `{"avatar_url":"..."}`, **not** `{"avatarUrl":"..."}`
- `{"start_now":true}`, **not** `{"startNow":true}`
- `{"body":"hello"}` only for chat send

Extra keys produce `400`.

### IDs and time

- All resource IDs are UUIDs.
- `time.Time` fields serialize as RFC3339, e.g. `2026-12-03T10:15:30Z`.
- `before` in chat history is a message UUID.

---

## API reference

### Public

| Method | Path | Description |
|---|---|---|
| `GET` | `/v1/health` | Liveness plus `env` and `version`. |
| `GET` | `/v1/avatars` | Preset DiceBear avatar choices. |
| `POST` | `/v1/auth/register` | Create account; optional `username`. |
| `POST` | `/v1/auth/login` | Exchange email/password for a JWT. |

### Profile

| Method | Path | Description |
|---|---|---|
| `GET` | `/v1/me` | Own profile, including email. |
| `PATCH` | `/v1/me` | Partial update: `name`, `username`, `avatar_url`, `bio`. |
| `GET` | `/v1/users/{username}` | Public profile, email omitted. |

Username rules: `3–30` chars, `^[a-z0-9_]+$`, case-insensitively unique. If
`username` is omitted at registration, one is generated from the email/name
with a UUID suffix on collision. Avatars are URL-based; there is no upload
endpoint. `name` max 100 chars; `bio` max 280; `avatar_url` must be an
`http(s)` URL up to 2048 chars or an empty string to clear it.

### Events

| Method | Path | Description |
|---|---|---|
| `POST` | `/v1/events` | Create event. Body: `title`, `description`, optional `category_id`, `visibility`, `scheduled_at`, `start_now`. |
| `GET` | `/v1/events?type=live&page=1&limit=20` | Public live feed; `type=upcoming` returns scheduled events. |
| `GET` | `/v1/events/{id}` | Single event. |
| `POST` | `/v1/events/{id}/start` | Host only; sets status `live` and `started_at`. |
| `POST` | `/v1/events/{id}/end` | Host only; sets `ended_at` and deletes the LiveKit room. |

Create rules:

- `title` is required.
- `visibility` defaults to `public`; allowed values are `public` and `private`.
- `start_now: true` creates a `live` event immediately.
- Otherwise `scheduled_at` must be a future RFC3339 timestamp.
- The host is added as an active `host` member on creation.

### Membership and audio

| Method | Path | Description |
|---|---|---|
| `POST` | `/v1/events/{id}/join` | Join as listener/host/prior role and return LiveKit credentials. |
| `POST` | `/v1/events/{id}/leave` | Mark membership as `left`. |
| `GET` | `/v1/events/{id}/members` | Active members ordered by role, with username and avatar. |
| `PATCH` | `/v1/events/{id}/members/{userID}/role` | Body `{"role":"speaker"}`; updates DB role and LiveKit publish permission. |

`POST /events/{id}/join` returns:

```json
{
  "data": {
    "token": "<livekit-jwt>",
    "server_url": "wss://your-project.livekit.cloud",
    "role": "listener"
  }
}
```

`can_publish` is granted to `host`, `co_host`, and `speaker`. Listeners can only
subscribe. Private rooms require active membership or an accepted invitation.

### Moderation (host only)

| Method | Path | Effect |
|---|---|---|
| `POST` | `/v1/events/{id}/mute-all` | Speakers become listeners; LiveKit publish disabled. |
| `POST` | `/v1/events/{id}/unmute-all` | Active listeners become speakers; publish enabled. |
| `POST` | `/v1/events/{id}/members/{userID}/mute` | Target becomes listener; publish disabled. |
| `POST` | `/v1/events/{id}/members/{userID}/kick` | Remove from LiveKit and mark membership `left`. |

### Chat

| Method | Path | Description |
|---|---|---|
| `GET` | `/v1/events/{id}/messages?limit=50&before=<uuid>` | History, oldest first; `before` pages backwards. |
| `POST` | `/v1/events/{id}/messages` | Body `{"body":"hello"}`; persists and broadcasts. |
| `GET` | `/v1/events/{id}/messages/ws?token=<jwt>` | Live room-scoped WebSocket feed. |

Every chat operation requires an active membership for that event. Non-members
get `403`.

---

## End-to-end example

```bash
BASE=http://127.0.0.1:8080/v1

# 1. Register (username is optional)
curl -sS "$BASE/auth/register" \
  -H 'Content-Type: application/json' \
  -d '{"name":"Ada","email":"ada@example.com","password":"password123","username":"ada"}'

# 2. Login
TOKEN=$(curl -sS "$BASE/auth/login" \
  -H 'Content-Type: application/json' \
  -d '{"email":"ada@example.com","password":"password123"}' \
  | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')

# 3. Profile
curl -sS "$BASE/me" -H "Authorization: Bearer $TOKEN"
curl -sS -X PATCH "$BASE/me" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"bio":"Building voice communities.","avatar_url":"https://api.dicebear.com/9.x/thumbs/svg?seed=Ada"}'

# 4. Start a room immediately
EVENT=$(curl -sS -X POST "$BASE/events" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"title":"Design review","description":"Weekly sync","visibility":"public","start_now":true}' \
  | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')

# 5. Join with audio + send chat
curl -sS -X POST "$BASE/events/$EVENT/join" -H "Authorization: Bearer $TOKEN"
curl -sS -X POST "$BASE/events/$EVENT/messages" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"body":"Hello room"}'

# 6. Read history
curl -sS "$BASE/events/$EVENT/messages?limit=20" -H "Authorization: Bearer $TOKEN"
```

---

## Chat protocol

### REST payloads

Send request:

```json
{ "body": "Hello room" }
```

Message object returned by both REST and WebSocket:

```json
{
  "id": "0e7f8a1c-...",
  "event_id": "b3d9c2f0-...",
  "user_id": "7a1e4b55-...",
  "name": "Ada",
  "username": "ada",
  "avatar_url": "https://api.dicebear.com/9.x/thumbs/svg?seed=Ada",
  "body": "Hello room",
  "created_at": "2026-12-03T10:15:30Z"
}
```

`GET /messages` fetches newest-first from the index, then reverses the page so
clients append in chronological order. Use the oldest returned `id` as `before`
for the next page.

### WebSocket frames

Connect with:

```text
ws://127.0.0.1:8080/v1/events/<event-id>/messages/ws?token=<api-jwt>
```

Client → server:

```json
{ "type": "message", "body": "Hello room" }
{ "type": "ping" }
```

Server → client:

```json
{ "type": "message", "data": { "...": "ChatMessage" } }
{ "type": "error", "message": "message cannot be empty" }
```

Notes:

- Membership is rechecked before every WebSocket message; a kicked user gets
  `You are no longer a member of this room.`
- Unknown `type` values and malformed JSON return an error frame.
- The server sends WebSocket pings every 30s; `ping` frames from the client are
  accepted as application-level keep-alives.
- Slow subscribers whose send buffer is full are disconnected so they cannot
  stall the room.

---

## Database schema

Migrations are applied in numeric order. Domain tables use UUID primary keys
via `pgcrypto`; the seeded `categories` lookup table uses a serial integer key.

| Migration | Creates / changes |
|---|---|
| `000001_create_users_table` | `users`, email index. |
| `000002_create_events_table` | `categories` (seeded), `events`, status/scheduled and visibility indexes. |
| `000003_create_event_members` | `event_members` with unique `(event_id, user_id)`. |
| `000004_create_event_members_access` | `event_invitations`, `event_access_requests`. |
| `000005_add_user_profile` | `users.username`, `users.bio`, unique lower(username), format and length checks. |
| `000006_create_event_messages` | `event_messages` and `(event_id, created_at DESC, id DESC)` index. |

### Tables

| Table | Key columns / constraints |
|---|---|
| `users` | `email` unique, bcrypt `password_hash`, `name`, case-insensitively unique `username`, `avatar_url`, `bio <= 280`, timestamps. |
| `categories` | Seeded: Technology, Business, Education, Health. |
| `events` | `host_id → users`, `room_name` unique, `visibility ∈ {public,private}`, `status ∈ {scheduled,live,ended,cancelled}`, optional `category_id`, `scheduled_at`, `started_at`, `ended_at`. |
| `event_members` | `(event_id,user_id)` unique, `role ∈ {host,co_host,speaker,listener}`, `status ∈ {active,left}`, `joined_at`. |
| `event_invitations` | Private-room invites; accepted invitations grant join access. |
| `event_access_requests` | Access-request records; schema present for future approval workflows. |
| `event_messages` | `(event_id,user_id,body,created_at)`; body 1–1000 chars after trim; cascades on event/user delete. |

`CheckEventAccess` currently grants access for public events, the host, active
members, and accepted invitations.

---

## Project layout

```text
cmd/
├── api/                         HTTP server and composition root
│   ├── main.go                  config load, DB connect, storage/hub wiring
│   ├── api.go                   router, middleware stack, route table
│   ├── auth.go                  register/login, JWT creation
│   ├── profile.go               /me, /avatars, /users/{username}
│   ├── events.go                event CRUD/status handlers
│   ├── event_members.go         join/leave/member list/role change
│   ├── livekit.go               LiveKit join token issuance
│   ├── moderation.go            host moderation + room shutdown
│   ├── chat.go                  chat REST + WebSocket handlers
│   ├── chat_hub.go              in-memory room fan-out
│   ├── middleware.go            JWT auth middleware
│   ├── json.go                  envelope/error readers and writers
│   ├── errors.go                standardized error responses
│   └── health.go                health handler
└── migrate/migrations/          numbered up/down SQL files

internal/
├── db/db.go                     pooled Postgres connection + ping
├── env/env.go                   typed env helpers
└── store/                       SQL implementations behind interfaces
    ├── storage.go               Storage aggregate + constructor
    ├── users.go                 user/profile queries
    ├── events.go                event queries + access check
    ├── event_members.go         membership/role queries
    └── messages.go              chat insert + cursor pagination
```

---

## Operations and hardening checklist

The current implementation is complete for local and single-instance use.
Before production rollout:

- [ ] Set a strong, secret `JWT_SECRET`; never reuse the local value.
- [ ] Move the CORS allowlist from `api.go` into configuration.
- [ ] Replace the process-local `chatHub` with Redis pub/sub (or similar) for
      multi-instance WebSocket fan-out and sticky-session-free scaling.
- [ ] Add explicit host authorization to the role-change endpoint.
- [ ] Add a bundled migration runner or CI step so schema version is enforced.
- [ ] Add automated tests (handler tests with an `httptest` server and store
      tests against a disposable Postgres container).
- [ ] Terminate TLS at the edge and use `wss://` for chat in production.
- [ ] Add rate limiting to login, register, and message send.

---

## Verification

```bash
go build ./...
go vet ./...
```

Smoke checks against a running server:

```bash
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/v1/health   # 200
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/v1/games    # 404
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/v1/me       # 400 (no token)
```

There is no automated test suite yet; the [end-to-end example](#end-to-end-example)
is the current integration smoke flow.
