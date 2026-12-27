# Tomato Live

Backend for food order dispatch and live tracking, built for one city doing
50,000 orders a day. One Go application with clear modules, using Postgres,
Redis and OSRM.

- [SETUP.md](SETUP.md): how to run and deploy it, and which keys you need
- [DEPLOY.md](DEPLOY.md): putting it on AWS, step by step
- [ARCHITECTURE.md](ARCHITECTURE.md): design, data model and guarantees
- [docs/DECISIONS.md](docs/DECISIONS.md): choices made where the brief was silent
- `/docs` on a running server: interactive API reference (`/openapi.json` for the spec)

Live API docs: https://tomatoluwucifer.duckdns.org/docs

## Setup

Needs Go 1.24 or later. In memory, with test hooks on:

    WEBHOOK_SECRET=whsec_aiopen_r2_test make run

Then open http://localhost:8080/docs, or run the simulator in another terminal:

    go run ./cmd/simulator -orders 5 -riders 5

With Docker Compose (Postgres, Redis, OSRM, HTTPS):

    cp .env.example .env    # fill in the values
    sudo make up

Compose also needs a prepared city map in `data/osrm` and a domain. See
[DEPLOY.md](DEPLOY.md) for both, and [SETUP.md](SETUP.md) for each variable.

## .env.example

```bash
ADDR=:8080
POSTGRES_PASSWORD=change-me
DATABASE_URL=postgres://tomato:change-me@postgres:5432/tomato?sslmode=disable
REDIS_ADDR=redis:6379
OSRM_URL=http://osrm:5000
JWT_SECRET=
# Test secret required by the brief
WEBHOOK_SECRET=whsec_aiopen_r2_test
ANTHROPIC_API_KEY=
ANTHROPIC_MODEL=
# Creates the only admin at startup
ADMIN_EMAIL=
ADMIN_PASSWORD=
# Space-separated browser origins allowed to open tracking sockets
ALLOWED_ORIGINS=
ENABLE_EVAL_HOOKS=false
DOMAIN=example.duckdns.org
# Must match the version that prepared the map
OSRM_IMAGE=ghcr.io/project-osrm/osrm-backend:v6.0.0
# S3 bucket for nightly backups
BACKUP_BUCKET=
# Optional rate limits (0 turns one off)
# LIMIT_LOGIN_PER_MINUTE=10
# LIMIT_ORDERS_PER_MINUTE=60
# LIMIT_PINGS_PER_SECOND=2
# LIMIT_SUPPORT_PER_MINUTE=5
```

Never commit `.env`.

## Test logins

| Role | Email | Password |
| --- | --- | --- |
| Customer | TODO | TODO |
| Restaurant | TODO | TODO |
| Rider | TODO | TODO |
| Admin | Set by `ADMIN_EMAIL` | Shared privately, not in this repo |

Create an account (role `customer`, `restaurant` or `rider`; password of 8 to
128 characters):

    curl -s https://tomatoluwucifer.duckdns.org/api/auth/register \
      -d '{"email":"customer@example.com","password":"CHOOSE_ONE","role":"customer"}'

Sign in with `POST /api/auth/login` using the same email and password. Send the
returned token as `Authorization: Bearer <token>`. Tokens last 24 h. A new
restaurant must set its location and menu before it can take orders (see below).

With `ENABLE_EVAL_HOOKS=true`, `POST /api/eval/actors` returns ready-made actors
and tokens without logins.

## Feature status

"Checked" means an end-to-end check in `contract_test.py`, run against a local
build with Postgres and Redis, without OSRM or an AI key. It is not a result
from the live server.

| Feature | Status |
| --- | --- |
| Order creation and idempotency | Built, checked |
| Order status changes | Built, main path checked; cancellation windows not checked |
| Signed, deduplicated payment webhook | Built, checked |
| Rider location pings | Built, checked; 60 s offline handling not checked |
| Offers, accept, late accept | Built, checked |
| WebSocket tracking | Built, checked for snapshot, status and location; ETA not checked |
| Eval test hooks, `/docs` | Built, checked |
| JWT auth | Built; role checks partly checked, register and login not checked |
| OSRM travel times | Built, not checked |
| Batching and rush hour | Built, not checked end to end |
| AI support and delay reasons | Built, not checked |
| Rate limiting | Built, not checked |
| Live traffic, restaurant listing, menu item removal, refunds | Not built |

Run the checks (creates test data; needs test hooks on):

    pip install websockets
    python3 contract_test.py http://localhost:8080

## Order flow

    customer   POST /api/orders                        PLACED
    provider   POST /api/payments/webhook              paid
    restaurant POST /api/orders/:id/status             ACCEPTED, then READY
    dispatcher offers the order to a rider
    rider      POST /api/riders/:id/offers/:offerId/accept
    rider      POST /api/orders/:id/status             PICKED_UP, then DELIVERED

## API

| Endpoint | Caller |
| --- | --- |
| `POST /api/auth/register`, `POST /api/auth/login` | Public |
| `GET /api/auth/me` | Any signed-in user |
| `PUT /api/restaurants/:id/location` | That restaurant |
| `PUT /api/restaurants/:id/menu/:itemId` | That restaurant |
| `GET /api/restaurants/:id/menu` | Any signed-in user |
| `POST /api/orders` (with `Idempotency-Key`) | Customer |
| `GET /api/orders/:id` | Parties to the order, admin |
| `POST /api/orders/:id/status` | By role, see below |
| `GET /api/orders/:id/track` (WebSocket) | Customer who owns the order |
| `POST /api/orders/:id/track-ticket` | Customer who owns the order |
| `POST /api/riders/:id/location` | That rider |
| `GET /api/riders/:id/offers` | That rider |
| `POST /api/riders/:id/offers/:offerId/accept` | That rider |
| `POST /api/payments/webhook` | Payment provider, by signature |
| `POST /api/support/ask` | Customer |
| `GET /api/admin/alerts`, `GET /api/admin/delays` | Admin |
| `POST /api/eval/actors` | Anyone, only with `ENABLE_EVAL_HOOKS=true` |

| Role | Status changes on their own orders |
| --- | --- |
| customer | `CANCELLED`, within the window |
| restaurant | `ACCEPTED` (paid orders), `READY`, `CANCELLED` within the window |
| rider | `PICKED_UP`, `DELIVERED` (assigned orders) |
| admin | `CANCELLED`, any order before pickup |

Errors share one shape: code, message, details and request ID.

### Set up a restaurant

Register with role `restaurant`, then use the returned ID and token. Set the
location before adding items.

    PUT /api/restaurants/:id/location      {"lat":28.55,"lng":77.55}
    PUT /api/restaurants/:id/menu/1        {"name":"Dosa","price":12000}

Prices are integers in paise. Sending the same item ID again replaces it.

### Create an order

    POST /api/orders   (header Idempotency-Key)
    {"restaurant_id":"2","items":[{"menu_item_id":"1","quantity":2}],"location":{"lat":28.55,"lng":77.55}}

The total is calculated by the server. Restaurants made by the test hook sell
item `"1"` at 10000.

### Tracking channel

WebSocket at `GET /api/orders/:id/track`. Send `Authorization: Bearer <token>`,
or from a browser call `POST /api/orders/:id/track-ticket` and connect with
`?ticket=<ticket>` (single use, 30 s).

    {"type":"snapshot","order":{"id":"5","status":"ACCEPTED","total":20000,"time_updated":"..."}}
    {"type":"status","order":{...}}
    {"type":"location","location":{"lat":28.55,"lng":77.55}}
    {"type":"eta","eta_seconds":900}

The server pings every 15 s and closes after `DELIVERED` or `CANCELLED`. After a
disconnect, connect again to get a fresh snapshot.

## Tests and load

    make test     # unit tests
    make sim      # 200 orders, 100 riders
    make load     # 300 orders in 2 minutes

Test results and how to run the store tests are in [SETUP.md](SETUP.md).

## Layout

| Path | Contents |
| --- | --- |
| `cmd/api`, `cmd/simulator` | Server and load simulator |
| `internal/` | Application modules |
| `db/migrations` | Schema, applied at startup |
| `scripts/`, `deploy/` | Deployment, backup, map build, checks |

## Known limits

- Menu items can be added or changed, but not removed.
- There is no endpoint that lists restaurants: customers need the ID.
- Travel times ignore live traffic.
- The AI model's wording is not checked against the returned facts.
- It runs on one server, so that server is a single point of failure.

## AI usage log

AI used to build the project (separate from the AI support feature, which calls
the Anthropic API at run time):

| Date | Tool | Used for | How it was checked |
|:---:| --- | --- | --- |
| 21-27 Dec 2026 | Claude + Codex | Design and code during development | User|
| 26 Dec 2026 | Claude | Code review | User|
| 27 Dec 2026 | Claude | Wrote `contract_test.py` | User check against live link |
| 27 Dec 2026 | Claude | Drafted this README | User|