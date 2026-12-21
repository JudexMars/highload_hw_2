"""Compare the Linux guest wall clock to its monotonic clock for 60 seconds."""

import time

start = time.monotonic()
offset = None
jumps = 0
while time.monotonic() - start < 60:
    before = time.monotonic()
    wall = time.time()
    after = time.monotonic()
    # Ignore samples where the observer was descheduled between clock reads.
    if after - before < 0.0005:
        new = wall - (before + after) / 2
        if offset is not None and abs(new - offset) > 0.001:
            jumps += 1
            print(f"elapsed {after - start:.3f} s   clock correction {(new - offset) * 1000:.3f} ms",
                  flush=True)
        offset = new
    time.sleep(0.005)

print(f"Wall-clock adjustments over 1 ms in 60 seconds: {jumps}")
