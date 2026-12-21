"""Compare the Linux guest wall clock to its monotonic clock for 35 seconds."""

import time

start = time.monotonic()
offset = time.time() - start
jumps = 0
while time.monotonic() - start < 35:
    new = time.time() - time.monotonic()
    if abs(new - offset) > 0.001:
        jumps += 1
        print(f"elapsed {time.monotonic() - start:.3f} s   clock correction {(new - offset) * 1000:.3f} ms",
              flush=True)
    offset = new
    time.sleep(0.005)

print(f"Wall-clock adjustments over 1 ms in 35 seconds: {jumps}")
