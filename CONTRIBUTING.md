# Contributing

You only need Docker. With Go 1.26 or later installed you can drop the
`docker run` part of the test command.

```sh
docker run --rm -v "${PWD}:/src" -w /src golang:1.26-bookworm go test -race ./...
docker build -t routestorm .
docker run --rm --init -v "${PWD}/results:/work/results" routestorm suite smoke
```

CI runs the same checks, plus `gofmt` and `go vet`.

## Layout

| Path | Contents |
|---|---|
| `cmd/routestorm` | Command line |
| `internal/engine` | Simulated engine |
| `internal/workload` | Seeded clients and how each request's ending is classified |
| `internal/runner` | Starts processes, applies faults, records history |
| `internal/checker` | The rules |
| `internal/suite`, `internal/report` | Parallel runs and reports |
| `internal/naive` | Deliberately broken control router |
| `presets` | Bundled scenarios, router profiles and suites |

## Ground rules

- **A new rule needs two tests:** one history it accepts and one it rejects.
- **The checker reads only the recorded history**, never live state.
- **Never turn missing evidence into a pass.** Report it as inconclusive.
- **Pin router versions** in the `Dockerfile` and re-run `suite full` after
  changing one.
- The project uses only Go's standard library. Please keep it that way unless
  a dependency clearly pays for itself.
