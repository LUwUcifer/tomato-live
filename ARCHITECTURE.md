# Architecture

One Go application. Postgres is the source of truth, Redis holds rider
positions, pub/sub, rate counters, tracking tickets and the Asynq job queue,
and OSRM provides road travel times.

```mermaid
flowchart TD
  C[Client apps] --> A
  R[Rider apps] --> A
  P[Payment provider] --> A
  A[Go application] --> PG[(Postgres)]
  A --> RD[(Redis)]
  A --> O[OSRM]
  A --> AI[Anthropic API]
```

A modular monolith was chosen over microservices: modules stay separate in code
while there is only one thing to deploy and run.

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
| `ratelimit` | Request limits |
| `pgstore` | Postgres and Redis storage |
| `memstore` | In-memory storage for tests and quick local runs |

## Data

Postgres tables: `users`, `restaurants`, `menu_items`, `riders`, `orders`,
`order_items`, `order_events`, `offers`, `idempotency_keys`, `payment_events`,
`outbox`, `admin_alerts`. A `route_stops` table exists but is not used yet.
Queries are written directly with pgx.

Redis keys: `riders:geo` (positions), `riders:seen` (last ping), `ticket:*`,
`rate:*`, plus Asynq's own keys.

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
| System | Order still unpaid 15 min after it was placed |
| System | Paid order not accepted within 2 min of payment |
| System | `READY` order with no rider for 10 min |

## Jobs and reliability

Each order change and its outbox row are written in one transaction. A relay
publishes outbox rows to Asynq, so a crash cannot lose a job; it may repeat one,
and handlers allow that. Dispatch never runs inside the HTTP request. A sweep
every 5 s recovers waiting orders, expires offers, handles silent riders and
applies the system cancellations.

## Dispatch

1. Find riders in Redis around the restaurant, widening from 3 to 5 to 8 km.
2. Skip riders who are offline, full, holding an offer, already carrying food,
   or who let this order's offer expire.
3. Rank up to 10 candidates by road time to the restaurant.
4. Offer to the best one for 30 s. On expiry, try the next.

**Rush hour** means over 85% of online riders within 10 km are busy. Then the
quickest rider with a free slot is used, compatible batches first, and waiting
orders are served oldest first. Otherwise idle riders come first.

**Batching:** a second order needs both restaurants within 500 m and at most
10 minutes of added delay, before anything is picked up. In rush hour a free
slot is enough, and a rider passing those limits is preferred.

## Guarantees

**One rider per order.** Postgres decides, not the dispatcher. A unique partial
index allows one pending offer per order. Reserve and accept lock the order,
then the rider, then the offer, and recheck under the lock.

**Capacity.** A slot is taken when the offer is made, and a database constraint
keeps `reserved_slots` between 0 and capacity.

**Late accept.** Accept compares the expiry time inside the same transaction, so
an expired offer returns 409 even before the expiry job runs. A repeat by the
winner returns 200.

**Duplicate requests.** An order with the same idempotency key and body returns
the first response; a different body returns 409. A repeated payment event
changes nothing.

**Offline rider.** Before pickup the order is released and dispatched again.
After pickup it stays assigned. Both raise an admin alert.

## Locations, tracking and ETA

A ping writes only to Redis and publishes the position. The WebSocket gateway
subscribes to the order and its rider, sends a snapshot, then changes. A slow
client skips old positions. The ETA is recalculated at most every 15 s.

| Stage | ETA basis |
| --- | --- |
| Cooking, no rider | Remaining prep (15 min total) plus travel |
| Rider assigned | Later of food ready and rider arrival, then delivery |
| Ready, no rider | 5 min assumed wait plus travel |
| Picked up | Rider to customer, including earlier batched stops |

If OSRM fails or a point is over 2 km from any road in the map, travel time is
straight-line distance x 1.3 at 20 km/h.

## Payments

`X-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256(secret, "<t>.<raw body>")>`,
compared in constant time. Bad signatures and timestamps over 5 minutes off get
401, wrong amounts 400. An order cannot be accepted until it is paid.

## AI support

The customer's identity comes from the token and ownership is checked before the
model is called. The model has four read-only tools bound to that one order:
status, timeline, ETA and delay reason. A reply that used no tool is rejected.
If there is no key or the call fails, a template answers. The response carries
the database facts beside the text.

Delay reasons: `awaiting_payment`, `restaurant_slow`, `kitchen_slow`,
`no_rider`, `rider_offline`, `slow_travel`. An order is late when its ETA passes
the promised time by more than 5 minutes.

## Scaling and trade-offs

5,000 riders pinging every 5 s is about 1,000 pings a second. That is an
estimate, not a load test. Further growth would mean sharding Redis keys by city
zone, then running more application instances and managed Postgres. The single
EC2 instance keeps cost low at the price of availability.
