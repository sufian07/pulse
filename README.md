# Pulse

[![CI](https://github.com/sufian07/pulse/actions/workflows/ci.yml/badge.svg)](https://github.com/sufian07/pulse/actions/workflows/ci.yml)

An uptime checker in Go. It watches web addresses on a schedule and reports when one goes down, slows down or recovers, without raising an alarm over a single lost request.

One binary, standard library only.

It remembers outages across restarts, sends alerts through [Hookline](https://github.com/sufian07/hookline), and serves a status page and Prometheus metrics.

**Live:** [sufian07.github.io/pulse](https://sufian07.github.io/pulse/), updated every 3 hours by a [scheduled job](#running-it-without-a-server). The picture below is a demo with one site made to fail.

![The status page: four dials on a red page, with one target up, one slow, one unreliable and one down](docs/status-page.jpg)

## Try it

```sh
go build ./cmd/pulse
./pulse -config pulse.example.json -once   # check everything once, print a table
./pulse -config pulse.example.json         # keep watching, log changes
```

`-for 5m` stops after that long. `-once` exits with 1 if any target failed, so it also works in scripts and CI. A mistake in the configuration exits with 2.

## Configuration

```json
{
  "listen": "127.0.0.1:8080",
  "state_file": "pulse-state.json",
  "workers": 10,
  "rules": { "fail_after": 3, "slow_after": 3, "recover_after": 2 },
  "targets": [
    { "name": "shop", "url": "https://shop.example.com/health", "interval": "30s", "timeout": "5s", "slow_after": "1s" }
  ]
}
```

| Setting | Default | Meaning |
|---|---|---|
| `listen` | none | Address of the status page, such as `127.0.0.1:8080`, or `:8080` for every network |
| `state_file` | none | Where to remember state between runs. Without it, every restart starts from nothing |
| `workers` | 10 | Most checks running at once |
| `rules.fail_after` | 3 | Failures in a row before a target is **down** |
| `rules.slow_after` | 3 | Slow answers in a row before it is **degraded** |
| `rules.recover_after` | 2 | Good answers in a row before it is **up** again |
| `interval` | `1m` | Time between checks of a target |
| `timeout` | `10s`, or the interval if shorter | Longest a check may take |
| `slow_after` | `2s` | An answer slower than this counts as slow |
| `expect_status` | any 2xx | Exact status to expect, such as 401 for an endpoint that must ask for a key |

Unknown settings are rejected, so a typo stops Pulse at startup instead of quietly turning a check off.

## Alerts

Pulse sends each change of state to a [Hookline](https://github.com/sufian07/hookline) source, which passes it on to whoever subscribes. Set both variables to turn alerts on:

| Variable | Meaning |
|---|---|
| `PULSE_HOOKLINE_URL` | The source's ingest URL. It contains the source's token, so keep it private |
| `PULSE_HOOKLINE_SECRET` | The source's signing secret |

The event type is `target.down`, `target.degraded` or `target.up`. The body looks like this, where `lasted_seconds` is how long the previous state lasted, so for a recovery it is the length of the outage:

```json
{
  "id": "JBSWY3DPEHPK3PXPJBSWY3DPEH",
  "target": "shop",
  "url": "https://shop.example.com/health",
  "from": "down",
  "to": "up",
  "reason": "responding again",
  "at": "2026-12-21T15:27:28Z",
  "lasted_seconds": 660
}
```

- **Unsent alerts are kept:** with a `state_file`, a change of state and its alert are saved in one write before sending, so an alert survives a restart. Only one that Hookline refuses for good (400, 409, 413 or 422) is dropped, and that is logged.
- **No alert doubled:** a resent alert keeps its idempotency key, so Hookline recognises it.
- **Never out of order:** an alert that cannot be sent holds up the ones behind it. "Up" arriving before its "down" would be worse than arriving late. Waits between tries grow from 1 second to 5 minutes.
- **Restarts are quiet:** with a `state_file`, an outage that was already reported is not reported again, and its length counts from before the restart.

## Status page and metrics

With `listen` set, Pulse serves:

| Path | What |
|---|---|
| `/` | A status page with a dial for each target. No JavaScript |
| `/api/status` | The same as JSON |
| `/metrics` | Prometheus metrics: `pulse_target_up`, `pulse_target_degraded`, `pulse_checks_total`, `pulse_check_duration_seconds` and `pulse_alerts_pending` |
| `/healthz` | Whether Pulse itself keeps checking: 503 if a target has gone unchecked for more than two intervals and a timeout |

The page takes the colour of the worst state, green, yellow or red, so it can be read from across a room. Pulse keeps 60 checks of each target and a clock has 60 marks, so each check is one mark on that target's dial, with the newest at the top. A slower answer is a longer mark, growing with every tenfold, so 50 ms and 5 s can share a dial. A failed check is a red dot.

There is no login, so anyone who can reach the address can read it. For that reason, none of these show target addresses or error texts, which can name internal hosts; those are only in the log. Target names are shown.

With a `state_file`, the last 60 checks survive a clean restart too. The counters in `/metrics` start again from zero, as Prometheus expects.

`-export DIR` writes the page, the files it uses and `status.json` to a directory when Pulse stops, for any static web host.

## Running it without a server

[`watch.yml`](.github/workflows/watch.yml) runs Pulse as a scheduled GitHub Actions job, watching [Hookline](https://github.com/sufian07/hookline) and [Ledgerline](https://github.com/sufian07/ledgerline) every 3 hours. It shows how short runs add up:

- **Each run watches for 5 minutes** (`-for 5m`), because one check cannot tell an outage from a lost request.
- **State passes from run to run** in the Actions cache: what is down, since when, which alerts are unsent, and recent history.
- **Someone always hears about it:** if an alert cannot be sent, for example because Hookline itself is down, the job fails, and GitHub sends an email. Without any alerts set up, it fails when a target is down.
- **Every 3 hours, on purpose:** the watched services are on a free plan that shares 750 hours a month, and each visit keeps them awake for at least 15 minutes. Checking every 30 minutes would use nearly all of it.

The trade-off is time: an outage can go unnoticed for up to 3 hours, and GitHub may start scheduled jobs late, or pause them after 60 days without activity in the repository. To notice within minutes, run Pulse on a machine that stays on.

## Design

```mermaid
flowchart LR
  S1[Schedule: target 1] --> J((jobs))
  S2[Schedule: target 2] --> J
  J --> W1[Worker] --> R((results))
  J --> W2[Worker] --> R
  R --> T[Tracker per target]
  T -->|state + alert, one write| F[(State file)]
  F --> D[Dispatcher] -->|signed| H[Hookline]
  T --> B[Board] --> P[Page, JSON, metrics]
```

- **Fixed worker pool:** many targets share a few workers, so a burst of slow sites cannot open unlimited connections.
- **No overlap:** a target slower than its interval is never checked twice at once.
- **Spread start:** first checks are spread over the interval instead of all firing together.
- **Clean shutdown:** on Ctrl+C or SIGTERM, nothing new starts, running checks finish, and their results count.
- **Pure state rules:** the tracker does no I/O and reads no clock, so its behaviour depends only on the results it is given.
- **A file, not a database:** Pulse is the only writer, and saves when a state or an alert changes and when it stops. The file is replaced in one step, so a crash leaves the old version or the new one, never half of each.
- **Honest outage length:** an outage is measured from its first failed check, not from when it was declared.

## Tests

```sh
go test -race ./...
```

The scheduler's tests use `testing/synctest`, which gives them a fake clock: ten minutes of 500 checks a minute run in well under a second, with the same result every time. CI also runs `go vet`, `govulncheck`, the race detector, the built binary against a real site, and Prometheus's own `promtool` on the metrics.

## Docker

Each push to `main` publishes an image for amd64 and arm64 to `ghcr.io/sufian07/pulse`. It holds only the static binary, certificates and time zones: no shell, and it runs as a non-root user. CI checks that each image is under 20 MB, runs it on both processors, and restarts it to check that its state survives in a volume.

```sh
docker run -d -p 8080:8080 -v "$PWD/deploy:/config:ro" -v pulse-state:/home/nonroot \
  ghcr.io/sufian07/pulse -config /config/docker.json
```

[`deploy/docker.json`](deploy/docker.json) watches Hookline and Ledgerline and serves the status page on port 8080.

## License

[MIT](LICENSE). The headings use [B612](https://github.com/polarsys/b612), a typeface made for cockpit screens, under the [SIL Open Font License](internal/web/b612-LICENSE.txt).
