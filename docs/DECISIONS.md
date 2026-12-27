# Open points

## Gaps found in the design
1. No menu or order-item tables, yet totals are server-calculated. Added menu_items and order_items.
2. The contract gives no request body for POST /api/orders, the status endpoint or location pings.
3. Unpaid PLACED orders are cancelled after 15 minutes. A later payment is flagged for refund.
4. Outside rush hour a busy rider is offered a second order only if no idle rider is found and it passes the batching limits.
5. Register, login and alert paths are not named. Chosen in router.go.
6. The contract does not give ID types or the money unit. IDs are JSON strings; total and amount are integers in the same unit.
7. Webhook status codes are our choice: 401 bad signature or timestamp, 400 bad event or amount, 404 unknown order, 200 duplicate.

8. time_updated is a response field set by the server, not a request field.
9. Tokens last 24 h and cannot be revoked. Login and register share a limit per IP.

10. The order request body is our proposal, not part of the contract.
11. A restaurant sets its location and menu after registering. It chooses the item IDs; items cannot be removed.
12. Dispatch starts at READY, as the brief says.

13. Ready orders with no rider assume a 5 minute wait in the ETA.

14. A rider or restaurant has the same ID as its user.
15. Menu item IDs are unique per restaurant, not globally.
16. Promised time is set at creation: 15 minutes prep plus straight-line fallback travel.
17. Queries use pgx directly; sqlc output is not generated.
18. Online status comes from Redis; the riders.online column is unused.
19. If Redis loses its data, assigned riders are treated as offline.
20. The one-second ticker runs dispatch only without a database. Tracking does not poll; it rereads the order every 15 s in case an announcement was lost.
21. In rush hour a rider with a free slot and nothing picked up may take a second order, without the batching limits; a rider who passes them is preferred. Added delay is measured against the rider serving that customer alone, on a route that collects both orders first. A batched ETA assumes all pickups come first, then drop-offs in the order placed; route_stops is not used. An offer is refused at accept if the rider has since picked up.
22. A rider holds at most one pending offer.
23. Every ping is published to the rider's channel, not only when the rider has orders: publishing with no subscriber is cheap and needs no lookup.
24. In rush hour, every trigger runs one pass over waiting orders, oldest first, one at a time. A slow OSRM slows that pass.
25. Raised login and order limits when eval hooks are on, so test traffic is not rejected.
26. A delay reason describes the current stage, not every earlier cause.

## From the design's "to confirm" list
- READY ends the restaurant cancellation window.
- Idle riders beat batching outside rush hour.
- Batching limits: 500 m and 10 minutes.
- Surge equals rush hour.
- OSRM ranks riders as well as computing ETA.
- City for the OSRM map: not chosen.
- Single-use ticket for browser WebSockets.
- Search radii, traffic factor, fallback ETA, rate limits, 5-minute tolerances.

## Delivery
27. OSRM may move a point at most 2 km to reach a road. Beyond that the fallback is used. In a batched table, one such point makes the whole request use the fallback.
28. The city map is a build input (`BBOX`, `PBF_URLS`), so choosing the city needs no code change.
