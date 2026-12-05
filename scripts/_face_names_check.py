"""End-to-end check: naming a candidate must show up on its event immediately."""

import json
import os
import sys
import urllib.error
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://192.168.50.20:8600")
PASS = os.environ["KANJIA_PASS"]

fails = []


def call(path, method="GET", body=None, token=None, timeout=60):
    data = None
    if body is not None:
        data = json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read() or b"{}")


def check(name, ok, detail=""):
    print(("PASS " if ok else "FAIL ") + name + (" - " + detail if detail else ""))
    if not ok:
        fails.append(name)


st, res = call("/api/auth/login", "POST", {"username": "admin", "password": PASS})
check("login", st == 200, str(st))
tok = res["token"]

st, ver = call("/api/version", token=tok)
print("version", ver.get("version"))

st, persons = call("/api/persons", token=tok)
rows = persons.get("persons") or []
check("persons listed", st == 200 and len(rows) > 0, f"{len(rows)} people")

# Find a candidate that has an event and no name yet.
st, cands = call("/api/faces/candidates?limit=200&scope=unknown&sort=quality", token=tok)
items = cands.get("candidates") or []
pick = next((c for c in items if c.get("event_id") and not c.get("name")), None)
if not pick:
    print("SKIP no unnamed candidate with an event - run a scan first")
    sys.exit(0 if not fails else 1)
print("candidate", pick["id"], "event", pick["event_id"], "score", pick.get("score"))

target = next((p for p in rows if p["name"] not in ("", None)), rows[0])
ev_id = pick["event_id"]

st, ev = call(f"/api/events/{ev_id}", token=tok)
before = [f for f in ev.get("faces") or [] if f.get("name")]
print("event faces before:", [(f.get("name"), f.get("score")) for f in ev.get("faces") or []])

st, out = call(f"/api/persons/{target['id']}/faces", "POST", {"candidate_id": pick["id"]}, tok)
check("enrol candidate", st in (200, 201), f"{st} {out.get('error', '')}")

st, ev = call(f"/api/events/{ev_id}", token=tok)
names = [f["name"] for f in ev.get("faces") or [] if f.get("name")]
check("event carries the name right away", target["name"] in names, str(names))

st, listing = call(f"/api/events?person={target['id']}&limit=200", token=tok)
hits = [e["id"] for e in listing.get("events") or []]
check("event appears under that person", ev_id in hits, f"{len(hits)} events")
check("person filter total", (listing.get("total") or 0) >= 1, str(listing.get("total")))

# A later pass that finds nobody must not erase the label: rescanning the same
# event goes through replaceFacesKeepingNames.
st, scan = call("/api/faces/scan", "POST", {"hours": 6, "limit": 8}, tok, timeout=300)
check("rescan still works", st == 200, f"{st} {scan.get('error', '')}")
st, ev2 = call(f"/api/events/{ev_id}", token=tok)
names2 = [f["name"] for f in ev2.get("faces") or [] if f.get("name")]
check("name survives a rescan", target["name"] in names2, str(names2))

print("FAILED:", fails if fails else "none")
sys.exit(1 if fails else 0)
