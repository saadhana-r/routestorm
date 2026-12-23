# Finding 001: retries can return to the worker that just failed

**Target:** vLLM Router 0.1.18.1, HTTP workers, `round_robin`
**Status:** reproduced; not reported upstream

## Symptom

One of three engines is killed. A request that has received no response fails
with HTTP 500 although the other two engines are healthy throughout.

## Cause

Each retry asks the policy for a worker again. Round-robin uses one counter
shared by all requests, so concurrent traffic can bring every attempt of one
request back to the dead worker until its attempts run out.

`src/routers/http/router.rs` does keep a `failed_workers` list, but it is filled
and used only for KV-aware routing or when session affinity is enabled. In other
cases the policy is called without it.

## Evidence

Suite `finding-001`: an engine is killed under 40 requests/s, 12 seeds each.

| Router setup | Runs with failed requests |
|---|---|
| Round-robin, 2 attempts | 12 of 12 |
| Round-robin, 2 attempts, `--session-affinity hard` | 0 of 12 |
| Round-robin, 5 attempts (default) | 0 of 12 |
| Cache-aware, 5 attempts (default) | 0 of 12 |
| sgl-router, 3 attempts | 0 of 12 |

The first two rows are the key ones: the only change is that retries skip
workers that already failed. sgl-router documents the same behaviour.

With the default 5 attempts the failure is occasional. During development it
appeared in 6 of 53 `crash-restart` runs at 20 requests/s.

An earlier batch, run while the machine was busy, showed 10 of 12 for the first
row and the same results for the rest.

## Reproduce

```sh
docker run --rm --init -v "${PWD}/results:/work/results" routestorm suite finding-001
```

## Not established

- Cache-aware routing takes the same path without the exclusion list, but no
  failure was seen with its default attempts. Fewer attempts were not tried.
- The exposure window ends once the worker is marked unhealthy or its circuit
  breaker opens, so impact depends on those settings.
- The latest code on `main` (commit `f2dd87f`, 2026-12-23) has the same logic, but was
  only read, not built or run.

## Related

The SMG gateway fixed the same class of problem in
[smg#2735](https://github.com/smg-project/smg/pull/2735). A quick search found
no matching issue in vllm-project/router; search again before reporting.
