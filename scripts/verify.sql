-- Invariants after a load test. Every "bad" count must be 0.
SELECT 'orders with two live accepted offers' AS check, count(*) AS bad FROM
  (SELECT order_id FROM offers WHERE status = 'ACCEPTED' GROUP BY order_id HAVING count(*) > 1) x
UNION ALL
SELECT 'riders over capacity now', count(*) FROM riders WHERE reserved_slots > capacity
UNION ALL
SELECT 'slot counts that disagree with held offers', count(*) FROM riders r
  WHERE r.reserved_slots <> (SELECT count(*) FROM offers f WHERE f.rider_id = r.id AND f.slot_held)
UNION ALL
-- Replays history: at each assignment, how many orders did the rider hold?
SELECT 'assignments that exceeded capacity', count(*) FROM (
  SELECT e.id FROM order_events e
  JOIN riders r ON r.id = e.actor_id
  WHERE e.event = 'RIDER_ASSIGNED' AND r.capacity < (
    SELECT count(*) FROM order_events p JOIN orders o ON o.id = p.order_id
    WHERE p.event = 'RIDER_ASSIGNED' AND p.actor_id = e.actor_id AND p.id <= e.id
      AND (COALESCE(o.delivered_at, o.cancelled_at) IS NULL
        OR COALESCE(o.delivered_at, o.cancelled_at) > e.at))
) x;
SELECT status, count(*), count(rider_id) AS with_rider FROM orders GROUP BY status;
