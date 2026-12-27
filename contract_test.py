#!/usr/bin/env python3
"""Contract test for Tomato Live.
   python3 contract_test.py https://tomatoluwucifer.duckdns.org
Needs ENABLE_EVAL_HOOKS=true. WebSocket check needs `pip install websockets`.
Creates test data on the target. Takes about 45 s (includes a late accept).
"""
import hashlib, hmac, json, sys, threading, time, uuid, urllib.request, urllib.error
from concurrent.futures import ThreadPoolExecutor

BASE = (sys.argv[1] if len(sys.argv) > 1 else "http://localhost:8080").rstrip("/")
SECRET = "whsec_aiopen_r2_test"
NEAR = {"lat": 28.55, "lng": 77.55}
fails = []

def call(method, path, body=None, token=None, headers=None):
    h = dict(headers or {})
    data = body if isinstance(body, bytes) else (json.dumps(body).encode() if body is not None else None)
    if data is not None: h["Content-Type"] = "application/json"
    if token: h["Authorization"] = "Bearer " + token
    try:
        with urllib.request.urlopen(urllib.request.Request(BASE + path, data, h, method=method), timeout=20) as r:
            raw, code = r.read(), r.status
    except urllib.error.HTTPError as e:
        raw, code = e.read(), e.code
    try: return code, json.loads(raw)
    except ValueError: return code, raw.decode(errors="replace")

def check(name, ok, got=""):
    print(("PASS " if ok else "FAIL ") + name + ("" if ok else f"  -> {got}"))
    if not ok: fails.append(name)

def pay(order, amount, event=None, secret=SECRET, ts=None):
    raw = json.dumps({"id": event or "evt_" + uuid.uuid4().hex, "type": "payment.succeeded",
                      "data": {"order_id": order, "amount": amount}}).encode()
    ts = ts or int(time.time())
    sig = hmac.new(secret.encode(), f"{ts}.".encode() + raw, hashlib.sha256).hexdigest()
    return call("POST", "/api/payments/webhook", raw, headers={"X-Signature": f"t={ts},v1={sig}"})

c, page = call("GET", "/docs"); check("GET /docs", c == 200, c)
c, spec = call("GET", "/openapi.json"); check("GET /openapi.json", c == 200 and "paths" in spec, c)

c, a = call("POST", "/api/eval/actors", {"riders": 3, "restaurants": 1, "customers": 2,
                                         "near": NEAR, "rider_capacity": 2})
check("POST /api/eval/actors", c == 200, (c, a))
if c != 200: sys.exit("eval hooks unavailable; stopping")
riders, rest, (cust, other) = a["riders"], a["restaurants"][0], a["customers"]
check("actor shape", all(r["id"] and r["token"] and r["capacity"] == 2 for r in riders), riders)

stop = threading.Event()
def ping(r): return call("POST", f"/api/riders/{r['id']}/location", NEAR, r["token"])
def keep_online(rs):
    while not stop.wait(5):
        for r in rs: ping(r)

def offers(r):
    c, o = call("GET", f"/api/riders/{r['id']}/offers", token=r["token"])
    return o["offers"] if c == 200 else []

def find_offer(order, rs, timeout=20):
    end = time.time() + timeout
    while time.time() < end:
        for r in rs:
            for o in offers(r):
                if o["order_id"] == order: return r, o["offer_id"]
        time.sleep(0.5)
    return None, None

def body(qty=2): return {"restaurant_id": rest["id"], "items": [{"menu_item_id": "1", "quantity": qty}], "location": NEAR}
def create(key, b=None): return call("POST", "/api/orders", b or body(), cust["token"], {"Idempotency-Key": key})
def status(o, s, actor): return call("POST", f"/api/orders/{o}/status", {"status": s}, actor["token"])

def ready_order():
    c, o = create(uuid.uuid4().hex)
    pay(o["id"], o["total"]); status(o["id"], "ACCEPTED", rest); status(o["id"], "READY", rest)
    return o["id"]

c, _ = call("POST", "/api/orders", body(), cust["token"]); check("missing Idempotency-Key is 400", c == 400, c)
key = uuid.uuid4().hex
with ThreadPoolExecutor(8) as ex: res = list(ex.map(lambda _: create(key), range(8)))
ids = {r[1].get("id") for r in res if isinstance(r[1], dict)}
check("8 parallel creates, one order", len(ids) == 1 and all(r[0] == 201 for r in res), res)
o = res[0][1]; oid = o["id"]
check("order JSON has id, status, total", o.get("status") == "PLACED" and o.get("total") == 20000, o)
c, _ = create(key, body(3)); check("same key, new body is 409", c == 409, c)
c, _ = call("GET", f"/api/orders/{oid}", token=cust["token"]); check("GET order", c == 200, c)
c, _ = call("GET", f"/api/orders/{oid}", token=other["token"]); check("other customer is 403", c == 403, c)
c, _ = call("GET", f"/api/orders/{oid}"); check("no token is 401", c == 401, c)

c, _ = status(oid, "ACCEPTED", rest); check("accept unpaid order is 409", c == 409, c)
c, _ = pay(oid, o["total"], secret="wrong"); check("bad signature is 401", c == 401, c)
c, _ = pay(oid, o["total"], ts=int(time.time()) - 600); check("stale timestamp is 401", c == 401, c)
c, _ = pay(oid, 1); check("wrong amount is 400", c == 400, c)
evt = "evt_" + uuid.uuid4().hex
c, _ = pay(oid, o["total"], evt); check("payment webhook is 200", c == 200, c)
c, _ = pay(oid, o["total"], evt); check("duplicate webhook is 200", c == 200, c)
c, _ = status(oid, "DELIVERED", rest); check("restaurant cannot set DELIVERED", c == 403, c)

ticket_c, t = call("POST", f"/api/orders/{oid}/track-ticket", token=cust["token"])
check("track ticket", ticket_c == 200, (ticket_c, t))
frames = []
def track():
    try:
        from websockets.sync.client import connect
    except ImportError:
        frames.append("skip"); return
    url = BASE.replace("http", "ws", 1) + f"/api/orders/{oid}/track?ticket={t['ticket']}"
    try:
        with connect(url) as ws:
            for m in ws: frames.append(json.loads(m)["type"])
    except Exception as e:
        frames.append(f"error: {e}")
tracker = threading.Thread(target=track, daemon=True); tracker.start(); time.sleep(1)

check("rider location is 204", all(ping(r)[0] == 204 for r in riders), "")
c, _ = call("POST", f"/api/riders/{riders[0]['id']}/location", NEAR, riders[1]["token"])
check("pinging as another rider is 403", c == 403, c)
threading.Thread(target=keep_online, args=(riders,), daemon=True).start()

status(oid, "ACCEPTED", rest); c, _ = status(oid, "READY", rest); check("ACCEPTED then READY", c == 200, c)
r, offer = find_offer(oid, riders)
check("rider receives offer", r is not None, "none in 20 s")
if r:
    holders = [x for x in riders if any(f["order_id"] == oid for f in offers(x))]
    check("only one rider holds the offer", len(holders) == 1, len(holders))
    thief = next(x for x in riders if x != r)
    c, _ = call("POST", f"/api/riders/{thief['id']}/offers/{offer}/accept", token=thief["token"])
    check("another rider accepting is 404", c == 404, c)
    accept = lambda _: call("POST", f"/api/riders/{r['id']}/offers/{offer}/accept", token=r["token"])
    with ThreadPoolExecutor(8) as ex: res = list(ex.map(accept, range(8)))
    check("8 parallel accepts all 200", all(x[0] == 200 for x in res), [x[0] for x in res])
    time.sleep(1); ping(r); time.sleep(1)
    c, _ = status(oid, "PICKED_UP", r); check("PICKED_UP", c == 200, c)
    c, _ = status(oid, "DELIVERED", r); check("DELIVERED", c == 200, c)
    tracker.join(10)
    if frames == ["skip"]: print("SKIP websocket (pip install websockets)")
    else: check("websocket snapshot, status, location", {"snapshot", "status", "location"} <= set(frames), frames)

late = ready_order()
r, offer = find_offer(late, riders)
check("offer for late-accept case", r is not None, "none")
if r:
    time.sleep(31)
    c, e = call("POST", f"/api/riders/{r['id']}/offers/{offer}/accept", token=r["token"])
    check("accept after 30 s is 409", c == 409, (c, e))
    nxt, offer2 = find_offer(late, [x for x in riders if x != r])
    check("order re-offered to another rider", nxt is not None, "none")
    if nxt:
        c, _ = call("POST", f"/api/riders/{nxt['id']}/offers/{offer2}/accept", token=nxt["token"])
        check("second rider accepts", c == 200, c)
stop.set()
print(f"\n{len(fails)} failed")
sys.exit(1 if fails else 0)
