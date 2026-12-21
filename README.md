# Pulse

[![CI](https://github.com/sufian07/pulse/actions/workflows/ci.yml/badge.svg)](https://github.com/sufian07/pulse/actions/workflows/ci.yml)

An uptime checker in Go. It watches web addresses on a schedule and reports when one goes down, slows down or recovers, without raising an alarm over a single lost request.

One binary, standard library only.

Status: checking and state tracking work. Remembering state across restarts, sending alerts to [Hookline](https://github.com/sufian07/hookline), and a status page with metrics are next.

## Try it

```sh
go build ./cmd/pulse
./pulse -config pulse.example.json -once   # check everything once, print a table
./pulse -config pulse.example.json         # keep watching, log changes
```

`-once` exits with 1 if any target failed, so it also works in scripts and CI. A mistake in the configuration exits with 2.

## Configuration

```json
{
  "workers": 10,
  "rules": { "fail_after": 3, "slow_after": 3, "recover_after": 2 },
  "targets": [
    { "name": "shop", "url": "https://shop.example.com/health", "interval": "30s", "timeout": "5s", "slow_after": "1s" }
  ]
}
```

| Setting | Default | Meaning |
|---|---|---|
| `workers` | 10 | Most checks running at once |
| `rules.fail_after` | 3 | Failures in a row before a target is **down** |
| `rules.slow_after` | 3 | Slow answers in a row before it is **degraded** |
| `rules.recover_after` | 2 | Good answers in a row before it is **up** again |
| `interval` | `1m` | Time between checks of a target |
| `timeout` | `10s`, or the interval if shorter | Longest a check may take |
| `slow_after` | `2s` | An answer slower than this counts as slow |
| `expect_status` | any 2xx | Exact status to expect, such as 401 for an endpoint that must ask for a key |

Unknown settings are rejected, so a typo stops Pulse at startup instead of quietly turning a check off.

## Design

```mermaid
flowchart LR
  S1[Schedule: target 1] --> J((jobs))
  S2[Schedule: target 2] --> J
  J --> W1[Worker] --> R((results))
  J --> W2[Worker] --> R
  R --> T[Tracker per target] --> L[State changes]
```

- **Fixed worker pool:** many targets share a few workers, so a burst of slow sites cannot open unlimited connections.
- **No overlap:** a target slower than its interval is never checked twice at once.
- **Spread start:** first checks are spread over the interval instead of all firing together.
- **Clean shutdown:** on Ctrl+C or SIGTERM, nothing new starts, running checks finish, and their results count.
- **Pure state rules:** the tracker does no I/O and reads no clock, so its behaviour depends only on the results it is given.
- **Honest outage length:** an outage is measured from its first failed check, not from when it was declared.

## Tests

```sh
go test -race ./...
```

The scheduler's tests use `testing/synctest`, which gives them a fake clock: ten minutes of 500 checks a minute run in well under a second, with the same result every time. CI also runs `go vet`, `govulncheck`, the race detector, and the built binary against a real site.
