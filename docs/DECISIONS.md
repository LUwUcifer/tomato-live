# Open points

## Gaps found in the design
1. No menu or order-item tables, yet totals are server-calculated. Added menu_items and order_items.
2. The contract gives no request body for POST /api/orders, the status endpoint or location pings.
3. Unpaid PLACED orders never time out.
4. "Fall back to a busy rider" versus batching limits: the code lets a busy rider take an order only if it passes CanBatch. Confirm.
5. Register, login and alert paths are not named. Chosen in router.go.
6. The contract does not give ID types or the money unit. IDs are JSON strings; total and amount are integers in the same unit.
7. Webhook status codes are our choice: 401 bad signature or timestamp, 400 bad event or amount, 404 unknown order, 200 duplicate.

8. time_updated is a response field set by the server, not a request field.
9. Tokens last 24 h and cannot be revoked. Login is not rate limited yet.

10. The order request body is our proposal, not part of the contract.
11. Restaurant registration captures no location, and there is no menu endpoint.
12. Dispatch starts at READY, as the brief says.

13. Ready orders with no rider assume a 5 minute wait in the ETA.

14. A rider or restaurant has the same ID as its user.
15. Menu item IDs are unique per restaurant, not globally.
16. Promised time is set at creation: 15 minutes prep plus straight-line fallback travel.
17. Queries use pgx directly; sqlc output is not generated.
18. Online status comes from Redis; the riders.online column is unused.
19. If Redis loses its data, assigned riders are treated as offline.
20. The one-second ticker is used only without a database.
21. In rush hour a rider with a free slot and nothing picked up may take a second order. The batching limits (500 m, 10 minutes) are not applied yet.
22. A rider holds at most one pending offer.

## From the design's "to confirm" list
- READY ends the restaurant cancellation window.
- Idle riders beat batching outside rush hour.
- Batching limits: 500 m and 10 minutes.
- Surge equals rush hour.
- OSRM ranks riders as well as computing ETA.
- City for the OSRM map: not chosen.
- Single-use ticket for browser WebSockets.
- Search radii, traffic factor, fallback ETA, rate limits, 5-minute tolerances.
