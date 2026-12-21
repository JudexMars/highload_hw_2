"""Check mixed traffic against the local Compose stack, including a stalled MinIO."""

import argparse
import json
import os
import re
import subprocess
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing, contextmanager
from http.client import HTTPConnection

from smoke import wait_for_api


def docker(*args):
    return subprocess.check_output(["docker", "compose", *args], text=True,
                                   stderr=subprocess.STDOUT).strip()


@contextmanager
def pause_minio(enabled):
    if enabled:
        docker("pause", "minio")
    try:
        yield
    finally:
        if enabled:
            docker("unpause", "minio")
            # A paused health check may have timed out. Let Compose refresh
            # the status before anyone tries to start the next API container.
            deadline = time.monotonic() + 30
            while docker("ps", "--format", "{{.Health}}", "minio") != "healthy":
                if time.monotonic() >= deadline:
                    raise TimeoutError("MinIO did not recover after unpause")
                time.sleep(0.5)


def connect():
    return HTTPConnection("127.0.0.1", int(os.getenv("HOST_PORT", "8080")), timeout=5)


def request(conn, method, path, payload=None):
    data = json.dumps(payload) if payload else None
    conn.request(method, path, body=data, headers={"Content-Type": "application/json"})
    response = conn.getresponse()
    content = response.read()
    url = response.getheader("X-Notification-URL")
    if response.status >= 400:
        assert not url, (response.status, url)
        return response.status, None, None
    return response.status, json.loads(content), url


def event(conn, url, action, uid):
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        status, body, _ = request(conn, "GET", url)
        if status == 200:
            assert (body["event_id"], body["action"], body["user_id"]) == (
                url.split("/")[-1], action, uid)
            return
        assert status == 404, (status, url)
        time.sleep(0.02)
    raise TimeoutError(url)


def audit_ids(logs, uid):
    return re.findall(rf" audit event_id=(\S+) action=UPDATE user_id={uid}$", logs, re.M)


def counters(conn):
    conn.request("GET", "/metrics")
    metric = conn.getresponse().read().decode()
    results = dict(re.findall(r'^notifications_total\{result="(\w+)"\} (\S+)$', metric, re.M))
    return tuple(int(float(results.get(key, 0))) for key in ("sent", "failed"))


def read_users(uid, start):
    names = []
    with closing(connect()) as conn:
        for i in range(400):
            time.sleep(max(0, start + i / 400 - time.monotonic()))
            status, body, _ = request(conn, "GET", f"/api/users/{uid}")
            assert status == 200 and body["id"] == uid
            names.append(body["name"])
    return names


def run(conn, mode):
    user = {"name": "initial", "email": "mixed@example.org"}
    status, created, url = request(conn, "POST", "/api/users", user)
    assert status == 201
    uid = created["id"]
    event(conn, url, "CREATE", uid)
    path = f"/api/users/{uid}"
    print(f"\n{mode} | user_id={uid} | one reader and one writer", flush=True)
    before_sent, before_failed = counters(conn)
    accepted = {}
    rejected = 0
    with pause_minio(mode != "normal"):
        with ThreadPoolExecutor(max_workers=1) as pool:
            start = time.monotonic()
            reads = pool.submit(read_users, uid, start)
            for i in range(200):
                time.sleep(max(0, start + i / 200 - time.monotonic()))
                name = f"version-{i + 1}"
                update = dict(user, name=name)
                status, body, url = request(conn, "PUT", path, update)
                if status == 503:
                    rejected += 1
                    continue
                assert status == 200 and body == dict(update, id=uid) and url
                accepted[name] = url
            names = reads.result()
        elapsed = time.monotonic() - start
        assert set(names) <= {"initial", *accepted}
        expected = 200 if mode == "normal" else 128
        assert list(accepted) == [f"version-{i + 1}" for i in range(expected)]
        ids = [url.split("/")[-1] for url in accepted.values()]
        assert len(set(ids)) == len(ids)
        status, body, _ = request(conn, "GET", path)
        assert status == 200 and body["name"] == next(reversed(accepted))
        logs = docker("logs", "--no-log-prefix", "api")
        assert audit_ids(logs, uid) == ids
        print(f"GET 200={len(names)} | PUT 200={len(ids)} 503={rejected} | {elapsed:.3f} s")
        print(f"Last committed={body['name']} | ordered audit entries={len(ids)}")
        if mode == "shutdown":
            start = time.monotonic()
            docker("stop", "api")
            elapsed = time.monotonic() - start
            exit_code = docker("ps", "-a", "--format", "{{.ExitCode}}", "api")
            assert exit_code == "0" and elapsed < 30, (exit_code, elapsed)
            logs = docker("logs", "--no-log-prefix", "api")
            failed = re.findall(r" notification failed event_id=(\S+)", logs)
            assert [item for item in failed if item in ids] == ids
            assert audit_ids(logs, uid) == ids
            print(f"SIGTERM to exit={elapsed:.2f} s | exit code={exit_code} | failed delivery={len(ids)}")
            return
    for url in accepted.values():
        event(conn, url, "UPDATE", uid)
        time.sleep(0.002)
    sent, failed = counters(conn)
    assert (sent - before_sent, failed - before_failed) == (len(ids), 0)
    print(f"MinIO objects checked={len(ids)} | sent={sent - before_sent} failed={failed - before_failed}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--shutdown", action="store_true", help="Finish by stopping the local API with MinIO paused")
    args = parser.parse_args()
    wait_for_api()
    print("Local Docker Compose | mixed GET + PUT | 200 updates per phase")
    with closing(connect()) as client:
        for phase in ["normal", "paused"] + (["shutdown"] if args.shutdown else []):
            run(client, phase)
    print("\nPASS  Audit order, committed state and delivery outcomes match accepted updates")
