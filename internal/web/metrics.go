package web

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/sufian07/pulse/internal/monitor"
	"github.com/sufian07/pulse/internal/status"
)

var escapeLabel = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// writeMetrics writes the Prometheus text format, version 0.0.4. There are few enough
// metrics that writing it out is simpler than depending on a client library.
func writeMetrics(w io.Writer, targets []status.Target, pendingAlerts int) {
	header := func(name, kind, help string) {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
	}
	label := func(target status.Target) string { return `target="` + escapeLabel.Replace(target.Name) + `"` }
	flag := func(name, help string, value func(monitor.State) bool) {
		header(name, "gauge", help)
		for _, target := range targets {
			if target.State != monitor.Unknown {
				fmt.Fprintf(w, "%s{%s} %d\n", name, label(target), toInt(value(target.State)))
			}
		}
	}

	flag("pulse_target_up", "Whether the target is up (degraded counts as up).",
		func(state monitor.State) bool { return state != monitor.Down })
	flag("pulse_target_degraded", "Whether the target answers correctly, but slowly.",
		func(state monitor.State) bool { return state == monitor.Degraded })

	header("pulse_checks_total", "counter", "Checks since Pulse started.")
	for _, target := range targets {
		fmt.Fprintf(w, "pulse_checks_total{%s,result=\"ok\"} %d\n", label(target), target.Checks-target.Failures)
		fmt.Fprintf(w, "pulse_checks_total{%s,result=\"failed\"} %d\n", label(target), target.Failures)
	}

	const duration = "pulse_check_duration_seconds"
	header(duration, "histogram", "How long checks took, including failed ones.")
	for _, target := range targets {
		for i, bound := range status.Buckets {
			fmt.Fprintf(w, "%s_bucket{%s,le=\"%s\"} %d\n", duration, label(target), seconds(bound), target.WithinBucket[i])
		}
		fmt.Fprintf(w, "%s_bucket{%s,le=\"+Inf\"} %d\n", duration, label(target), target.Checks)
		fmt.Fprintf(w, "%s_sum{%s} %s\n", duration, label(target), seconds(target.TotalLatency))
		fmt.Fprintf(w, "%s_count{%s} %d\n", duration, label(target), target.Checks)
	}

	header("pulse_alerts_pending", "gauge", "Alerts still to be sent.")
	fmt.Fprintf(w, "pulse_alerts_pending %d\n", pendingAlerts)
}

func seconds(d time.Duration) string { return strconv.FormatFloat(d.Seconds(), 'g', -1, 64) }

func toInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
