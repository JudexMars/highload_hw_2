"""Run wrk in the API network namespace and cross-check Prometheus counters."""

import os
import re
import shlex
import subprocess
import sys
import time
from urllib.request import urlopen


BASE = "http://127.0.0.1:" + os.getenv("HOST_PORT", "8080")


def command(*args):
    print("$", shlex.join(args), flush=True)
    subprocess.run(args, check=True)


def http_counters():
    with urlopen(BASE + "/metrics", timeout=5) as response:
        metrics = response.read().decode()
    pattern = (r'^(http_requests_total|http_request_duration_seconds_sum)'
               r'\{code="(\d+)",endpoint="/api/users",method="GET"\} (.*)$')
    return {(metric, code): float(value)
            for metric, code, value in re.findall(pattern, metrics, re.MULTILINE)}


def main():
    duration = sys.argv[1] if len(sys.argv) > 1 else "60s"
    command("docker", "compose", "ps", "--format", "{{.Service}} {{.Image}} {{.Status}}")
    cid = subprocess.check_output(["docker", "compose", "ps", "-q", "api"], text=True).strip()
    scope = '{{range .Config.Env}}{{if eq (index (split . "=") 0) "LIMIT_SCOPE"}}{{.}}{{end}}{{end}}'
    print(subprocess.check_output(["docker", "inspect", "-f", scope, cid], text=True).strip())
    with urlopen(BASE + "/api/users", timeout=5) as response:
        print("GET /api/users before wrk:", response.read().decode().strip())
    before = http_counters()
    command("docker", "compose", "run", "--rm", "-T", "--no-deps", "wrk",
            "-t12", "-c500", "-d" + duration, "http://localhost:8080/api/users")
    time.sleep(0.5)
    after = http_counters()
    print("GET /api/users  |  Prometheus counter deltas")
    for metric, code in sorted(after):
        if metric != "http_requests_total":
            continue
        count = int(after[metric, code] - before.get((metric, code), 0))
        if count:
            duration = ("http_request_duration_seconds_sum", code)
            elapsed = after[duration] - before.get(duration, 0)
            print(f"HTTP {code}  {count}  server avg {elapsed * 1000 / count:.4f} ms")


if __name__ == "__main__":
    main()
