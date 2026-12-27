# Setup

## Requirements

| For | You need |
| --- | --- |
| Quick local run | Go 1.24+ (`make` optional) |
| Real stores locally | Also Postgres and Redis (Docker is easiest) |
| Deployment | An EC2 instance, a domain, an S3 bucket, a city map |

## Keys and settings

| Variable | Needed | What it is and where to get it |
| --- | --- | --- |
| `JWT_SECRET` | Always; the app will not start without it | Signs login tokens. Generate: `openssl rand -hex 32` |
| `WEBHOOK_SECRET` | For payments; every webhook is rejected without it | The brief requires `whsec_aiopen_r2_test` |
| `ANTHROPIC_API_KEY` | Optional | For AI-written support answers. Create it in the Anthropic Console (console.anthropic.com). Usage is billed. Without it, a template answers |
| `ANTHROPIC_MODEL` | Optional | Defaults to `claude-haiku-5-5` |
| `POSTGRES_PASSWORD` | Docker Compose | Choose one, letters and digits only |
| `DATABASE_URL` | For Postgres | Empty means in-memory storage. Must contain the same password |
| `REDIS_ADDR` | With Postgres | Default `redis:6379` |
| `OSRM_URL` | Optional | Default `http://osrm:5000` |
| `ADMIN_EMAIL`, `ADMIN_PASSWORD` | For admin endpoints | Creates the admin at startup |
| `ENABLE_EVAL_HOOKS` | For the simulator and evaluation | `true` enables `/api/eval/actors` |
| `DOMAIN` | Docker Compose | Host name Caddy gets a certificate for |
| `OSRM_IMAGE` | Optional | Must match the version that built the map |
| `BACKUP_BUCKET` | Backups | S3 bucket name |
| `ALLOWED_ORIGINS` | Browser clients on another domain | Space-separated origins |
| `ADDR` | Optional | Default `:8080` |

No map API key is needed, since OSRM is self-hosted. No AWS keys go in `.env`:
the server uses an IAM role. Never commit `.env` or an API key.

Rate limits can be changed with `LIMIT_LOGIN_PER_MINUTE`,
`LIMIT_ORDERS_PER_MINUTE`, `LIMIT_PINGS_PER_SECOND` and
`LIMIT_SUPPORT_PER_MINUTE` (defaults 10, 60, 2, 5; the first two become 60 and
300 with test hooks on; 0 turns a limit off).

## Run locally, in memory

    WEBHOOK_SECRET=whsec_aiopen_r2_test make run

This sets a development `JWT_SECRET`, turns test hooks on and listens on
`:8080`. Open http://localhost:8080/docs. Data is lost on restart.

## Run locally, with Postgres and Redis

    docker run -d --name tomato-pg -p 5432:5432 \
      -e POSTGRES_USER=tomato -e POSTGRES_PASSWORD=tomato -e POSTGRES_DB=tomato postgres:17
    docker run -d --name tomato-redis -p 6379:6379 redis:7

    JWT_SECRET=dev-only ENABLE_EVAL_HOOKS=true WEBHOOK_SECRET=whsec_aiopen_r2_test \
    ADMIN_EMAIL=admin@example.com ADMIN_PASSWORD=change-me-now \
    DATABASE_URL='postgres://tomato:tomato@localhost:5432/tomato?sslmode=disable' \
    REDIS_ADDR=localhost:6379 OSRM_URL=http://localhost:5000 \
    go run ./cmd/api

Without OSRM on port 5000, ETAs use the straight-line estimate. Add
`ANTHROPIC_API_KEY=...` to try AI support. The app does not read `.env` itself;
only Docker Compose does.

## Try it

    curl -s localhost:8080/api/eval/actors -d \
      '{"riders":1,"restaurants":1,"customers":1,"near":{"lat":28.55,"lng":77.55},"rider_capacity":2}'

Take the restaurant ID and customer token from the reply:

    curl -s localhost:8080/api/orders \
      -H "Authorization: Bearer CUSTOMER_TOKEN" -H "Idempotency-Key: demo-1" \
      -d '{"restaurant_id":"RESTAURANT_ID","items":[{"menu_item_id":"1","quantity":1}],"location":{"lat":28.56,"lng":77.56}}'

The simulator does the whole flow, including payment:

    go run ./cmd/simulator -orders 5 -riders 5

## Tests

    make test

Store tests need real servers and **wipe both**, so use throwaway ones:

    TEST_DATABASE_URL='postgres://...' TEST_REDIS_ADDR=localhost:6379 go test ./internal/pgstore/

Load tests, against a server with test hooks on:

    make sim      # 200 orders, 100 riders
    make load     # 300 orders in 2 minutes
    go run ./cmd/simulator -base https://your.domain -orders 300 -window 2m

The simulator exits 1 on a double assignment, a rider over capacity, a late
accept that succeeds or an undelivered order. Then run `scripts/verify.sql` on
the database; every `bad` count must be 0.

Results on a development sandbox with Postgres and Redis on the same machine,
**without OSRM**, with sped-up riders (not the deployed server):

| Run | Delivered | Most held by one rider | Ready to assigned (p50 / p95) |
| --- | --- | --- | --- |
| 200 orders, 100 riders | 200 | 1 | 1.2 s / 2.2 s |
| 300 orders in 2 min, 100 riders | 300 | 1 | 1.2 s / 2.1 s |
| 150 orders, 25 riders (`-restaurants 3 -window 30s -speed 200`) | 150 | 2 | 30 s / 68 s |

## Deploy to the cloud

See [DEPLOY.md](DEPLOY.md) for the step-by-step AWS guide, including backup,
restore and updates.

## Troubleshooting

| Symptom | Likely cause |
| --- | --- |
| Exits with `JWT_SECRET is required` | Variable not set |
| Webhook returns 401 | Wrong or missing secret, or clock over 5 min off |
| Simulator cannot create actors | `ENABLE_EVAL_HOOKS` is not `true` |
| 429 responses | Rate limit; see the variables above |
| `osrm` container restarting | Map files missing from `data/osrm` |
| Support `source` is `template` | No API key, or the call failed (see logs) |
