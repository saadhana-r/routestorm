# Finding 001: retries can return to the worker that just failed

**Target:** vLLM Router 0.1.18.1, HTTP workers, `cache_aware` (default) and `round_robin`
**Status:** reproduced; not reported upstream

## Symptom

One of three engines is killed. A request that has received no response fails
with HTTP 500 although the other two engines are healthy throughout.

## Cause

Each retry asks the policy for a worker again, without saying which worker just
failed.

- **Cache-aware** picks the least loaded worker unless enough of the prompt is
  cached somewhere. A dead worker has no load, so it keeps being picked until
  its circuit breaker opens, by default after 10 failures.
- **Round-robin** shares one counter between all requests, so concurrent
  traffic can bring every attempt of one request back to the dead worker.

`src/routers/http/router.rs` does keep a `failed_workers` list, but it is filled
and used only for KV-aware routing or when session affinity is enabled.

## Evidence

Suite `finding-001`, 12 seeds each. The health checks are set to be fast; with
the 60-second default the dead worker stays eligible for longer.

| Router setup | Traffic | Runs with failed requests |
|---|---|---|
| Cache-aware, 5 attempts (both default) | 6 requests/s | 5 of 12 |
| Cache-aware, 2 attempts | 40 requests/s | 12 of 12 |
| Round-robin, 5 attempts | 6 requests/s | 0 of 12 |
| Round-robin, 2 attempts | 40 requests/s | 12 of 12 |
| Round-robin, 2 attempts, `--session-affinity hard` | 40 requests/s | 0 of 12 |
| sgl-router, 3 attempts | 6 and 40 requests/s | 0 of 24 |

A rerun on 2026-12-25 (Linux without Docker, one experiment at a time) gave the
same counts except round-robin with 2 attempts: 11 of 12.

The two round-robin rows with 2 attempts isolate the cause: the only change is
that retries skip workers that already failed.

Light traffic is worse for the default setup because the circuit breaker needs
10 failures to open, which takes longer when requests are rare.

Round-robin with 5 attempts also fails occasionally: 6 of 53 `crash-restart`
runs at 20 requests/s during development.

Counts vary between runs. A repeat of the suite on 2026-12-25 gave 6 of 12 for
the first row, 11 of 12 for round-robin with 2 attempts, and the same results for
the other rows.

## Correction

The first version of this page said no failure was seen with cache-aware
routing. That test used only heavy traffic, and an engine without a tokenizer
endpoint. Both are fixed in the suite.

## Reproduce

```sh
docker run --rm --init -v "${PWD}/results:/work/results" routestorm suite finding-001
```

## Related

The SMG gateway fixed the same class of problem in
[smg#2735](https://github.com/smg-project/smg/pull/2735).
