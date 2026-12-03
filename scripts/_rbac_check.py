"""End-to-end check for accounts and roles.

Creates a viewer, proves it can read everything and change nothing, proves the
last admin cannot be demoted or deleted, then deletes the viewer and shows its
token stops working. Leaves the database exactly as it found it.

    KANJIA_BASE=http://127.0.0.1:8600 KANJIA_PASS_FILE=... py -3 scripts/_rbac_check.py
"""
import json
import os
import sys
import urllib.error
import urllib.request

BASE = os.environ.get("KANJIA_BASE", "http://127.0.0.1:8600")
PASS = os.environ.get("KANJIA_PASS", "")
if not PASS and os.environ.get("KANJIA_PASS_FILE"):
    PASS = open(os.environ["KANJIA_PASS_FILE"], encoding="utf-8").read().strip()

USER = "rbac_viewer"
FIRST = "viewer-pass-1234"
SECOND = "viewer-pass-5678"
ok = 0


def call(method, path, token=None, body=None):
    data = None if body is None else json.dumps(body).encode()
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(BASE + path, data, headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            raw = r.read()
            return r.status, (json.loads(raw) if raw.strip() else {})
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw) if raw.strip() else {}
        except ValueError:
            return e.code, {"raw": raw.decode("utf-8", "replace")}


def check(name, cond, detail=""):
    global ok
    if cond:
        ok += 1
        print(f"ok   {name}" + (f" - {detail}" if detail else ""))
    else:
        print(f"FAIL {name} - {detail}")
        sys.exit(1)


def login(user, password):
    return call("POST", "/api/auth/login", None, {"username": user, "password": password})


# --- admin side -----------------------------------------------------------
st, body = login("admin", PASS)
check("admin logs in", st == 200 and body.get("token"), f"{st}")
admin = body["token"]
check("login reports the role", body.get("role") == "admin", f"{body.get('role')}")

st, body = call("GET", "/api/users", admin)
check("admin lists accounts", st == 200, f"{st}")
check("the list names the caller", body.get("me") == "admin", f"{body.get('me')}")
check("both roles are offered", sorted(body.get("roles") or []) == ["admin", "viewer"], f"{body.get('roles')}")
admin_id = next((u["id"] for u in body.get("users", []) if u["username"] == "admin"), "")
check("the admin row is present", bool(admin_id))

# Clean slate if a previous run died halfway.
for u in body.get("users", []):
    if u["username"] == USER:
        call("DELETE", "/api/users/" + u["id"], admin)

st, body = call("POST", "/api/users", admin, {"username": USER, "password": FIRST, "role": "viewer"})
check("create a viewer", st == 201, f"{st} {body}")
viewer_id = (body.get("user") or {}).get("id", "")
check("the new account has the viewer role", (body.get("user") or {}).get("role") == "viewer", f"{body.get('user')}")
check("the new account must change its password", (body.get("user") or {}).get("must_change_password") is True)

st, body = call("POST", "/api/users", admin, {"username": USER, "password": FIRST, "role": "viewer"})
check("a duplicate name is refused", st == 409, f"{st} {body}")
st, body = call("POST", "/api/users", admin, {"username": "rbac_tmp", "password": FIRST, "role": "root"})
check("an unknown role is refused", st == 400, f"{st} {body}")
st, body = call("POST", "/api/users", admin, {"username": "rbac_tmp", "password": "short", "role": "viewer"})
check("a short password is refused", st == 400, f"{st} {body}")

# --- viewer side ----------------------------------------------------------
st, body = login(USER, FIRST)
check("the viewer can log in", st == 200, f"{st} {body}")
viewer = body["token"]
check("the viewer login reports its role", body.get("role") == "viewer", f"{body.get('role')}")

st, body = call("POST", "/api/auth/password", viewer, {"old": FIRST, "new": SECOND})
check("the viewer can change its own password", st == 200, f"{st} {body}")
st, body = login(USER, SECOND)
check("the viewer logs in with the new password", st == 200, f"{st}")
viewer = body["token"]

for path in ("/api/events?limit=1", "/api/cameras", "/api/system/info", "/api/recordings?limit=1"):
    st, body = call("GET", path, viewer)
    check(f"viewer reads {path.split('?')[0]}", st == 200, f"{st}")

st, body = call("PUT", "/api/settings", viewer, {"motion_threshold": 0.01})
check("viewer cannot change settings", st == 403, f"{st} {body}")
check("the refusal says read_only", body.get("code") == "read_only", f"{body.get('code')}")
st, body = call("POST", "/api/cameras", viewer, {"name": "nope", "did": "x"})
check("viewer cannot add a camera", st == 403, f"{st}")
st, body = call("GET", "/api/users", viewer)
check("viewer cannot list accounts", st == 403, f"{st}")

# --- the last admin stays ------------------------------------------------
st, body = call("GET", "/api/users", admin)
admins = [u for u in body.get("users", []) if u.get("role") == "admin"]
if len(admins) == 1:
    st, body = call("PATCH", "/api/users/" + admin_id, admin, {"role": "viewer"})
    if st == 200:
        # Never leave the instance without an admin: undo, then fail.
        call("PATCH", "/api/users/" + admin_id, admin, {"role": "admin"})
    check("the last admin cannot be demoted", st == 409, f"{st} {body}")
    st, body = call("DELETE", "/api/users/" + admin_id, admin)
    check("you cannot delete your own account", st == 409, f"{st} {body}")
else:
    print(f"skip the last-admin checks: {len(admins)} admins exist")

# --- delete takes the sessions with it -----------------------------------
st, body = call("DELETE", "/api/users/" + viewer_id, admin)
check("delete the viewer", st == 200, f"{st} {body}")
st, body = call("GET", "/api/events", viewer)
check("the deleted viewer's token stops working", st == 401, f"{st}")
st, body = call("GET", "/api/users", admin)
check("only the admin is left", (body.get("count") or 0) == 1, f"{body.get('count')}")

print("RBAC OK")
