# RouteStorm

[![CI](https://github.com/saadhana-r/routestorm/actions/workflows/ci.yml/badge.svg)](https://github.com/saadhana-r/routestorm/actions/workflows/ci.yml)

**Fault-injection testing for LLM inference routers.**

LLM services run many copies of a model behind a router. RouteStorm starts a
real, unmodified router in front of simulated engines, breaks an engine while
it is streaming, and checks whether clients were treated correctly.

- **Real routers.** Ships with vLLM Router and sgl-router, and takes any other
  by command line.
- **Real faults.** Engines are separate processes that get killed or frozen.
- **Runs on a laptop.** No GPU, Kubernetes, model download, account or API key.

![Request timeline: requests turn red when an engine crashes behind a broken router](docs/timeline.png)

*Each line is one request. The control router keeps sending requests to a
crashed engine (shaded); red ones broke a rule.*

## Quick start

You need [Docker](https://docs.docker.com/get-docker/) and Git.

```sh
git clone https://github.com/saadhana-r/routestorm.git
cd routestorm
docker build -t routestorm .
docker run --rm --init -v "${PWD}/results:/work/results" routestorm suite
```

The suite takes about a minute and a half. Then open `results/report.html`.
These commands work in PowerShell, macOS and Linux shells.

## Test your own router

The router has to be in the same container, so extend the image:

```dockerfile
FROM routestorm
COPY my-router /usr/local/bin/
```

```sh
docker build -t my-test .
docker run --rm --init -v "${PWD}/results:/work/results" my-test run -scenario crash-restart -- my-router --port '{port}' --backends '{workers}'
```

RouteStorm fills in the port and engine addresses. Keep the quotes: PowerShell
removes the braces without them.

Requirements and file formats are in [docs/configuration.md](docs/configuration.md).

## Commands

| Command | Purpose |
|---|---|
| `suite [smoke, full, finding-001 or FILE]` | Run many experiments in parallel |
| `run -router NAME -scenario NAME` | Run one experiment |
| `list` | Show bundled routers, scenarios and suites |

Exit status is 0 when results are as expected, so both work in CI.

## What is checked

| Rule | Meaning |
|---|---|
| `terminates` | Every request ends before the client deadline |
| `integrity` | No missing, repeated or mixed-up tokens, and no stream silently cut short |
| `failover` | A request that got no response is retried on a healthy engine |
| `recovery` | Failures stop within the detection budget |
| `rejoin` | An engine that comes back gets traffic again |

A stream interrupted by a crash may fail, but it must fail *visibly*. If a
fault could not have exposed a problem, for example by hitting an idle engine,
the run is reported as inconclusive rather than passed.

## How it works

```
seeded workload ──> real router ──> engine processes  <── crash, freeze
       │                                   │
       └── what clients saw ──> checker <──┘ what engines received
                                   │
                              HTML report
```

Tokens are named `<request>#<index>`, which makes any loss, repeat or mix-up
detectable. Requests arrive on a fixed schedule even if the router stalls. The
checker works only from the recorded history, saved with every run.

## Results

vLLM Router 0.1.18.1 and sgl-router 0.1.0, three engines, seeds 1-3. The
profiles use short health checks and timeouts; see `presets/routers`.

| Router | Crash and restart | Freeze and resume |
|---|---|---|
| Control (deliberately broken) | Fails 3 rules | Fails 2 rules |
| vLLM Router, round-robin | Passes* | Passes |
| vLLM Router, cache-aware | Passes* | Fails `terminates` in 1 of 3 |
| sgl-router, round-robin | Passes | Passes |

\* Usually. **A vLLM Router retry can return to the engine that just failed**, so
a request can fail while healthy engines are available. With the default policy
and retries this happened in 5 of 12 runs under light traffic, and in 11 or 12 of 12
runs with two attempts. See [finding 001](docs/finding-001-retry-same-worker.md).

This is not a ranking. The routers have different settings, and three seeds
cannot rule out rare failures.

## Limitations

- Engines simulate timing only. Results say nothing about GPU speed.
- Faults are crash and freeze. Network faults and lost cache events are not
  covered yet.
- The workload is seeded, but routers are real concurrent programs, so rare
  failures do not appear in every run.
- Cache-aware routing is tested for failures, not for cache hit rate.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Licensed under [MIT](LICENSE).
