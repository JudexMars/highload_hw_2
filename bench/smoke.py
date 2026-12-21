"""Exercise the Docker API, including delivery through the MinIO mailbox."""

import json
import os
import time
from urllib.error import HTTPError
from urllib.request import Request, urlopen

BASE = "http://127.0.0.1:" + os.getenv("HOST_PORT", "8080")


def wait_for_api():
    # Compose can report a running container before the MinIO bucket is ready.
    deadline = time.monotonic() + 20
    while (remaining := deadline - time.monotonic()) > 0:
        try:
            with urlopen(BASE + "/api/users", timeout=min(1, remaining)) as response:
                if response.status == 200 and isinstance(json.load(response), list):
                    return
                raise AssertionError(f"Unexpected response from {BASE}/api/users")
        except HTTPError as exc:
            if exc.code < 500:
                raise
        except OSError:
            pass
        time.sleep(0.1)
    raise TimeoutError(f"API at {BASE} did not become ready within 20 seconds")


def call(method, path, status, payload=None):
    data = json.dumps(payload).encode() if payload is not None else None
    req = Request(BASE + path, data=data, method=method, headers={"Content-Type": "application/json"})
    try:
        response = urlopen(req, timeout=5)
    except HTTPError as exc:
        response = exc
    with response:
        body = response.read()
        if response.status != status:
            raise AssertionError((method, path, response.status, body))
        print(f"{method} {path} {response.status} {body.decode().strip()}".rstrip())
        return json.loads(body) if body and status < 400 else None, response.headers.get("X-Notification-URL")


def check_delivery(url, action, uid):
    for attempt in range(30):
        try:
            with urlopen(BASE + url, timeout=5) as response:
                event = json.load(response)
                assert event["event_id"] == url.split("/")[-1]
                assert event["user_id"] == uid and event["action"] == action
                print(f"MinIO GET {event['event_id']}.json -> {action} user_id={uid}")
                return
        except HTTPError as exc:
            if exc.code != 404:
                raise
            time.sleep(0.1)
    raise AssertionError(f"Delivery timeout for {url}")


def main():
    wait_for_api()
    alice = {"name": "Alice", "email": "alice@example.org"}
    call("POST", "/api/users", 400, {"name": "Alice", "email": "invalid"})
    created, first = call("POST", "/api/users", 201, alice)
    uid = created["id"]
    assert uid > 0 and created == dict(alice, id=uid)
    path = f"/api/users/{uid}"
    found, _ = call("GET", f"/users/{uid}", 200)
    assert found == created
    changed = dict(alice, name="Alicia")
    updated, second = call("PUT", path, 200, changed)
    assert updated == dict(changed, id=uid)
    users, _ = call("GET", "/api/users", 200)
    assert updated in users
    _, third = call("DELETE", path, 204)
    call("GET", path, 404)
    for url, action in [(first, "CREATE"), (second, "UPDATE"), (third, "DELETE")]:
        check_delivery(url, action, uid)
    print("PASS  CRUD, invalid input, notification IDs and actions")


if __name__ == "__main__":
    main()
