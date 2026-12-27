# Architecture

One Go application (modular monolith). Postgres is the source of truth. Redis
holds rider positions, pub/sub, rate counters, tracking tickets and the Asynq
queue. OSRM provides road travel times. Sized for one city at 50,000 orders a day
(about 0.6 orders/s on average).

## Diagram

```mermaid
flowchart LR
  C[Customer] -->|HTTPS, WebSocket| CD[Caddy TLS]
  R[Rider] -->|pings, accept| CD
  RS[Restaurant] --> CD
  P[Payment provider] -->|signed webhook| CD
  CD --> API[API handlers]
  subgraph APP[Go application]
    API
    RL[Outbox relay]
    W[Dispatch worker]
    SW[Sweep, every 5 s]
    HUB[Tracking hub]
  end
  API --> PG[(Postgres)]
  API -->|GEOADD, PUBLISH| RD[(Redis)]
  RL --> PG
  RL -->|enqueue| RD
  RD --> W
  W --> PG
  W --> RD
  W --> OSRM[OSRM]
  SW --> PG
  SW --> RD
  RD -->|pub/sub| HUB
  API --> AI[Anthropic API]
```

### Dispatch and accept

```mermaid
sequenceDiagram
  participant RS as Restaurant
  participant API
  participant PG as Postgres
  participant W as Worker
  participant R as Rider
  RS->>API: status READY
  API->>PG: order and outbox row in one transaction
  PG-->>W: relay publishes a dispatch job
  W->>PG: lock order and rider, reserve slot, insert offer (30 s)
  R->>API: GET offers
  R->>API: accept
  API->>PG: lock order, rider, offer and recheck expiry
  alt offer still pending and in time
    API-->>R: 200 with order
  else expired or taken
    API-->>R: 409 offer_unavailable
  end
```

## Modules (`internal/`)

| Module | Responsibility |
| --- | --- |
| `api` | HTTP handlers, auth checks, WebSocket, docs |
| `auth` | Password hashing and JWT |
| `order` | State machine and cancellation windows |
| `dispatch` | Rider selection, rush hour, batching |
| `jobs` | Outbox relay, Asynq worker, periodic sweep |
| `realtime` | Tracking messages, fan-out, tickets |
| `routing`, `eta` | OSRM client, fallback, ETA rules |
| `payment` | Webhook signature verification |
| `support` | AI answers and delay classification |
| `ratelimit`, `httpx`, `config` | Limits, error shape, settings |
| `model` | Shared types and the storage interface |
| `pgstore` / `memstore` | Postgres and Redis storage / in-memory storage |

## Data model

```mermaid
erDiagram
  users ||--o| restaurants : "is"
  users ||--o| riders : "is"
  users ||--o{ orders : "places"
  restaurants ||--o{ menu_items : "sells"
  restaurants ||--o{ orders : "receives"
  orders ||--o{ order_items : "contains"
  orders ||--o{ order_events : "history"
  orders ||--o{ offers : "offered as"
  riders ||--o{ offers : "receives"
  riders |o--o{ orders : "carries"
  orders ||--o{ payment_events : "paid by"
  users ||--o{ idempotency_keys : "owns"
  orders {
    bigint id PK
    text status
    bigint rider_id FK
    bigint total_paise
    timestamptz paid_at
    timestamptz promised_at
    timestamptz rider_wait_since
    boolean refund_needed
  }
  riders {
    bigint id PK
    int capacity
    int reserved_slots
  }
  offers {
    bigint id PK
    bigint order_id FK
    bigint rider_id FK
    text status
    timestamptz expires_at
    boolean slot_held
  }
  idempotency_keys {
    bigint customer_id PK
    text key PK
    text body_hash
    jsonb response
  }
```

Also: `outbox`, `admin_alerts`, `schema_migrations`, and `route_stops` (created,
not used). Money is an integer in paise.

| Constraint | What it protects |
| --- | --- |
| Unique index `one_pending_offer (order_id) WHERE status = 'PENDING'` | One live offer per order |
| `CHECK reserved_slots BETWEEN 0 AND capacity` | Rider capacity |
| `PRIMARY KEY (customer_id, key)` on idempotency keys | One order per key |
| `PRIMARY KEY event_id` on payment events | Webhook applied once |

| Redis key | Contents |
| --- | --- |
| `riders:geo` | GEO set of latest positions |
| `riders:seen` | Sorted set of last ping times |
| `ticket:*` | Single-use WebSocket tickets, 30 s |
| `rate:*` | Rate-limit counters |
| `track:order:*`, `track:rider:*` | Pub/sub channels |

## Order lifecycle

```mermaid
stateDiagram-v2
  [*] --> PLACED
  PLACED --> ACCEPTED: paid
  ACCEPTED --> READY
  READY --> PICKED_UP
  PICKED_UP --> DELIVERED
  PLACED --> CANCELLED
  ACCEPTED --> CANCELLED
  READY --> CANCELLED
```

Rider assignment is a field on the order, not a status. Illegal transitions
return 409.

| Who cancels | When |
| --- | --- |
| Customer | While `PLACED`, or within 15 s of acceptance, before `READY` |
| Restaurant | While `PLACED`, or within 1 min of acceptance, before `READY` |
| Admin | Any time before `PICKED_UP` |
| System | Unpaid 15 min after placing |
| System | Paid but not accepted within 2 min of payment |
| System | `READY` with no rider for 10 min |

## Guarantees

**One rider per order.** Postgres decides, not the dispatcher. Reserve and accept
lock the order, then the rider, then the offer, and recheck under the lock. The
partial unique index backs this up.

**One pending offer per rider.** Enforced by the rider row lock and a recheck, not
by an index.

**Late accept.** An offer is refused when `now >= expires_at`, where `now` is the
application time at which the request was handled. This returns 409 even if the
expiry job has not run. A repeat accept by the winner returns 200.

**No lost jobs.** The order change and its outbox row commit together. Delivery is
at least once, so handlers are idempotent. The 5 s sweep recovers anything missed.

**Offline rider** (no ping for 60 s). Before pickup the order is released and
dispatched again. After pickup it stays assigned. Both raise an admin alert.

## Rider scoring

The ranking is lexicographic, not a weighted score.

1. **Filter:** online, free slot, no pending offer, nothing picked up, has not let
   this order's offer expire.
2. **Search:** radius 3, then 5, then 8 km, at most 10 candidates per ranking.
3. **Preference:** normally idle riders first at every radius, then a busy rider
   whose order can be batched. In rush hour (over 85% of online riders within
   10 km busy), compatible batches first, and waiting orders oldest first.
4. **Tie-break:** shortest road time to the restaurant.

Batching limits: restaurants within 500 m, at most 10 min added delay. In rush
hour a free slot is enough and the limits only set preference.

Not scored: live traffic, prep time remaining, rider acceptance history, fairness
of earnings, vehicle type. A weighted score would be the next step once there is
data to tune the weights.

## Travel time and traffic

Today: self-hosted OSRM with no live traffic (`TrafficFactor` is 1). If OSRM fails
or a point is over 2 km from a road, time is straight-line distance x 1.3 at
20 km/h. The 2 km limit stops an out-of-map point snapping to the map edge and
getting a nonsense time.

| Option | Gain | Cost |
| --- | --- | --- |
| Current OSRM | No per-call fee, local latency | Ignores traffic |
| OSRM with time-of-day `TrafficFactor` | Very small change | Same factor everywhere |
| OSRM with segment speed files (`osrm-customize`) | Traffic per road, still self-hosted | Needs a speed data source and a refresh job |
| Google Routes API, Compute Route Matrix | Live traffic | Billed per element; traffic-aware is a higher tier; `TRAFFIC_AWARE_OPTIMAL` is capped at 100 elements |
| Mapbox Matrix API, `driving-traffic` | Live traffic | Default 10 coordinates and 30 requests a minute |

Vendor limits and prices change; check them before adopting.

Recommended path (not built): keep OSRM to shortlist, ask a traffic provider only
for the top 3 candidates, cache results for a short time by map cell (subject to
the provider's terms), use a short timeout and fall back to OSRM. `routing.Router`
and `routing.Matrix` are the seam for this.

Cost illustration: 50,000 orders x 3 elements is 150,000 elements a day for one
ranking per order. Re-offers, batching checks and ETA refreshes add to it.

## Locations, tracking and ETA

A ping never touches Postgres: one rate-limit script, then `GEOADD`, `ZADD` and
`PUBLISH` in one transaction. The token proves who the rider is.

Tracking is a WebSocket. The hub sends a snapshot, then changes. A slow client
skips old positions. ETA is recalculated at most every 15 s.

| Stage | ETA basis |
| --- | --- |
| Cooking, no rider | Remaining prep (15 min total) plus travel |
| Rider assigned | Later of food ready and rider arrival, then delivery |
| Ready, no rider | 5 min assumed wait plus travel |
| Picked up | Rider to customer, including earlier batched stops |

### Scaling location writes

5,000 riders pinging every 5 s is about 1,000 pings/s, roughly 4,000 Redis
commands/s. This is an estimate; it has not been load tested.

Likely limits, and what to do:

1. **Dispatch reads.** `GEOSEARCH` returns every rider within 10 km with no count
   limit, then loads them from Postgres. Cap it, and keep rush-hour ratios as
   counters.
2. **Fan-out.** Each app instance subscribes to every rider channel. Publish only
   for riders with tracked orders, or subscribe per rider.
3. **One Redis, one GEO key.** Split keys by city zone, then shard. Searches near a
   boundary must query both zones.
4. **Client volume.** Ping less often when idle or stationary, or batch pings.

## Payments

`X-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256(secret, "<t>.<raw body>")>`,
compared in constant time. Bad signatures and timestamps over 5 minutes off get
401, wrong amounts 400. An order cannot be accepted until it is paid. A payment
arriving after cancellation is flagged `refund_needed`; no refund is issued.

## AI support

Identity comes from the token and ownership is checked before the model is
called. The model has four read-only tools bound to that order. A reply that used
no tool is rejected. Without a key, or on failure, a template answers.

## Trade-offs

| Choice | Why | Price |
| --- | --- | --- |
| Modular monolith | One thing to deploy and debug | Scales as one unit |
| Row locks in Postgres | Correctness survives crashes and extra instances | Contention on busy riders; handlers wait on locks |
| Offers polled by riders | Matches the required contract | Delay and polling load; push would be better |
| Outbox plus queue | No job lost between database and queue | Extra moving parts, up to 200 ms relay delay |
| Positions in Redis only | Cheap high-rate writes | No history; if Redis is lost, assigned riders look offline |
| 30 s offers, one rider at a time | Simple, no accept race between riders | Several ignored offers add minutes |
| Rider who ignores an offer is excluded from that order | No repeat offers to an unresponsive rider | In a thin area the order can time out and cancel |
| WebSocket over SSE | Ping and close handling in one channel | Browsers need a ticket; SSE would be simpler |
| Single EC2 instance | Low cost | Single point of failure |
