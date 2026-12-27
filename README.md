# Tomato Live

Order dispatch and live tracking: a Go modular monolith on Postgres, Redis and
OSRM. API docs are at `/docs`, the spec at `/openapi.json`. Design choices and
known gaps are in [docs/DECISIONS.md](docs/DECISIONS.md).

## Run locally

    make test     # unit tests
    make run      # in-memory store, test hooks on, nothing else needed

With the real stores (and no OSRM, which means straight-line travel times):

    JWT_SECRET=dev ENABLE_EVAL_HOOKS=true WEBHOOK_SECRET=whsec_aiopen_r2_test \
    DATABASE_URL=postgres://... REDIS_ADDR=localhost:6379 go run ./cmd/api

The full stack is `make up`; see Deploy. Migrations run at startup.

## Simulator

The target needs `ENABLE_EVAL_HOOKS=true`.

    make sim      # 200 orders, 100 riders
    make load     # 300 orders in 2 minutes
    go run ./cmd/simulator -base https://your.domain -orders 300 -window 2m

It places, pays for and delivers orders through the public API. It also repeats
order requests, replays and forges webhooks, ignores some offers and then
accepts them late, and taps accept twice. It exits 1 on a double assignment, a
rider over capacity, a late accept that succeeds or an undelivered order.
`-help` lists the flags. Afterwards, on the database, `scripts/verify.sql`
checks the same rules from the server's side.

Results on a development sandbox with Postgres and Redis on the same machine,
**without OSRM**, riders moving at sped-up rates:

| Run | Delivered | Most held by one rider | Ready to assigned (p50 / p95) |
| --- | --- | --- | --- |
| 200 orders, 100 riders | 200 | 1 | 1.2 s / 2.2 s |
| 300 orders in 2 min, 100 riders | 300 | 1 | 1.2 s / 2.1 s |
| 150 orders, 25 riders (`-restaurants 3 -window 30s -speed 200`) | 150 | 2 | 30 s / 68 s |

The third run starves dispatch of riders so that rush hour and batching happen;
its waits are queueing for a free rider. `verify.sql` returned 0 for all checks
after it. The slowest assignments in the first two runs (33 s and 64 s) follow
ignored offers.

## Order request

    POST /api/orders   (header Idempotency-Key)
    {"restaurant_id":"2","items":[{"menu_item_id":"1","quantity":2}],"location":{"lat":28.55,"lng":77.55}}

Restaurants made by the test hook sell item "1" at 10000. Registered
restaurants cannot take orders yet: they have no location or menu endpoint.

## Roles

| Role | Status changes on their own orders |
| --- | --- |
| customer | CANCELLED, within the window |
| restaurant | ACCEPTED (paid orders), READY, CANCELLED within the window |
| rider | PICKED_UP, DELIVERED (assigned orders) |
| admin | CANCELLED any order before pickup |

`time_updated` is set by the server on each status change.

## Tracking channel

WebSocket at `GET /api/orders/:id/track`, for the customer who owns the order.
Send `Authorization: Bearer <token>`, or from a browser call
`POST /api/orders/:id/track-ticket` and connect with `?ticket=<ticket>` (single
use, 30 s).

    {"type":"snapshot","order":{"id":"5","status":"ACCEPTED","total":20000,"time_updated":"..."}}
    {"type":"status","order":{...}}
    {"type":"location","location":{"lat":28.55,"lng":77.55}}
    {"type":"eta","eta_seconds":900}

`location` and `status` messages are sent as changes happen, through Redis
pub/sub. The ETA is recalculated at most every 15 s. A slow client skips old
positions. The server pings every 15 s and closes after DELIVERED or CANCELLED.
After a disconnect, connect again to get a fresh snapshot. If OSRM fails or a
point is off the map, the ETA uses straight-line distance x 1.3 at 20 km/h.

## How it holds up

**No double assignment.** Postgres decides, not the dispatcher. An order has at
most one pending offer (a unique partial index). Reserving and accepting lock the
order, then the rider, and recheck under the lock. A slot is taken when the offer
is made, and a database constraint keeps reserved slots within capacity.

**Late accept.** Accept compares the offer's expiry with the current time inside
the same transaction, so an expired offer returns 409 even if the expiry job has
not run. A repeated accept by the winner returns 200.

**Location writes.** A ping touches only Redis: one GEO write, one last-seen
write and one publish. Postgres is not involved. 5,000 riders pinging every 5 s
is about 1,000 pings a second (an estimate, not load tested). The next step
would be to shard the keys by city zone.

## Support and limits

`POST /api/support/ask` takes `{"question", "order_id"?}` and answers from the
caller's own order. Without `ANTHROPIC_API_KEY`, or if the model fails, a
template answers. `facts` in the response come from the database; the model's
wording is not checked against them. Admins see late orders at
`GET /api/admin/delays`.

| Limit | Variable | Default | With eval hooks on |
| --- | --- | --- | --- |
| Register and login, per IP per minute | `LIMIT_LOGIN_PER_MINUTE` | 10 | 60 |
| Orders, per customer per minute | `LIMIT_ORDERS_PER_MINUTE` | 60 | 300 |
| Pings, per rider per second | `LIMIT_PINGS_PER_SECOND` | 2 | 2 |
| Support, per customer per minute | `LIMIT_SUPPORT_PER_MINUTE` | 5 | 5 |

0 turns a limit off.

## Deploy (one EC2 instance)

1. Launch Ubuntu 24.04 **ARM** on a t4g.medium with 30 GB of disk. Open ports
   80 and 443 to everyone and 22 to your IP only. Attach an Elastic IP and
   point a domain (a free DuckDNS name works) at it.
2. Create a private S3 bucket. Give the instance an IAM role allowing
   `s3:PutObject` on it. A lifecycle rule can delete old dumps.
3. On the server: clone the repo, then `sudo scripts/setup-ec2.sh` (Docker,
   AWS CLI, swap, nightly backup at 03:00 IST).
4. `cp .env.example .env && chmod 600 .env`, then fill in `POSTGRES_PASSWORD`
   (also inside `DATABASE_URL`; letters and digits only), `JWT_SECRET`
   (`openssl rand -hex 32`), `DOMAIN`, `BACKUP_BUCKET`, the admin login and, for
   AI support, `ANTHROPIC_API_KEY` and `ANTHROPIC_MODEL`. For evaluation set
   `ENABLE_EVAL_HOOKS=true` and keep `WEBHOOK_SECRET=whsec_aiopen_r2_test`.
5. On your laptop, build the map (usage is at the top of
   `scripts/prepare-osrm.sh`) and copy `data/osrm/city.osrm*` to the server.
6. `sudo make up`, then check `https://DOMAIN/docs` and run
   `go run ./cmd/simulator -base https://DOMAIN -orders 5 -riders 5`.
7. Run `sudo scripts/backup.sh` once and confirm the file is in S3.

With the test hooks on, anyone who can reach the server can create accounts and
tokens. Turn them off after evaluation and change `JWT_SECRET`.

**Restore** (replaces the current data):

    aws s3 cp s3://BUCKET/tomato-DATE.dump restore.dump
    sudo docker compose stop app
    sudo docker compose exec -T postgres pg_restore -U tomato -d tomato --clean --if-exists < restore.dump
    sudo docker compose start app

This is one machine: if it fails, the service is down and changes since the last
backup can be lost.
