# Configuration

Scenarios, router profiles and suites are JSON files. Use a bundled one by name
(`routestorm list`) or your own by path. Unknown fields are rejected, so typos
do not go unnoticed.

## Scenario

```json
{
  "name": "crash-restart",
  "description": "One engine is killed mid-stream, then restarted",
  "engines": 3,
  "rate_per_second": 20,
  "length_ms": 16000,
  "tokens": 40,
  "first_token_ms": 100,
  "between_token_ms": 20,
  "deadline_ms": 8000,
  "detect_budget_ms": 4000,
  "rejoin_budget_ms": 6000,
  "faults": [
    {"at_ms": 3000, "kind": "crash", "engine": 1},
    {"at_ms": 9000, "kind": "restart", "engine": 1}
  ]
}
```

| Field | Meaning |
|---|---|
| `rate_per_second`, `length_ms` | Average arrival rate and how long requests keep arriving |
| `tokens`, `first_token_ms`, `between_token_ms` | Shape of every response |
| `deadline_ms` | A request open longer than this breaks `terminates` |
| `detect_budget_ms` | After losing an engine, failures must stop within this time |
| `rejoin_budget_ms` | A returned engine must get new traffic within this time |

| Fault | Effect | Undone by |
|---|---|---|
| `crash` | Process killed; connections close | `restart` |
| `freeze` | Process stopped; connections stay open but silent, like a hung GPU | `resume` |

The budgets are your requirements, not properties of the router. A router with
60-second health checks will break a 6-second rejoin budget by design.

## Router profile

```json
{
  "name": "my-router",
  "description": "My router, default settings",
  "command": ["my-router", "--port", "{port}", "--backends", "{workers}"]
}
```

| Placeholder | Becomes |
|---|---|
| `{port}` | Port the router must listen on, at 127.0.0.1 |
| `{metrics_port}` | A second free port |
| `{model}` | Name of the served model |
| `{workers}` | One argument per engine, such as `http://127.0.0.1:20001`. Must be an argument by itself |

The router must stay in the foreground, answer `GET /health` with 200 when
ready, and forward streaming `POST /v1/completions` requests.

## Suite

```json
{
  "name": "my-suite",
  "description": "What this shows",
  "runs": [
    {"router": "vllm-fast", "scenario": "crash-restart", "seeds": [1, 2, 3], "expect": "any"}
  ]
}
```

`expect` is `pass`, `fail:<rules>` for exactly those rules, or `any` for results
that vary between runs. Errors and inconclusive runs never count as expected.
