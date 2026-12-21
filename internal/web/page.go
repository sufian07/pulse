package web

import (
	"fmt"
	"time"

	"github.com/sufian07/pulse/internal/monitor"
	"github.com/sufian07/pulse/internal/status"
)

type pageData struct {
	Summary string
	State   monitor.State // the worst state of any target
	Updated string
	Live    bool // served by a running Pulse, rather than exported to files
	Targets []pageTarget
}

type pageTarget struct {
	Name        string
	State       monitor.State
	Label       string // the state in words
	For         string // how long it has been in this state
	Latency     string
	LastCheck   string
	SuccessRate string
	Bars        []pageBar
}

type pageBar struct {
	Kind  string // good, slow or bad
	Title string
}

func newPageData(targets []status.Target, now time.Time, live bool) pageData {
	data := pageData{Live: live, Updated: now.UTC().Format("2006-01-02 15:04:05 UTC")}
	count := map[monitor.State]int{}
	for _, target := range targets {
		count[target.State]++
		data.Targets = append(data.Targets, newPageTarget(target, now, live))
	}

	total := len(targets)
	switch {
	case count[monitor.Down] > 0:
		data.State, data.Summary = monitor.Down, someAre(count[monitor.Down], total, "down")
	case count[monitor.Degraded] > 0:
		data.State, data.Summary = monitor.Degraded, someAre(count[monitor.Degraded], total, "slow")
	case count[monitor.Unknown] > 0:
		data.State, data.Summary = monitor.Unknown, "Waiting for the first checks"
	default:
		data.State, data.Summary = monitor.Up, "Everything is up"
	}
	return data
}

func someAre(count, total int, what string) string {
	verb := "are"
	if count == 1 {
		verb = "is"
	}
	return fmt.Sprintf("%d of %d targets %s %s", count, total, verb, what)
}

func newPageTarget(target status.Target, now time.Time, live bool) pageTarget {
	result := pageTarget{Name: target.Name, State: target.State, Label: target.State.String()}
	switch target.State {
	case monitor.Unknown:
		result.Label = "waiting"
	case monitor.Degraded:
		result.Label = "slow"
	}
	if !target.Since.IsZero() {
		result.For = inWords(now.Sub(target.Since))
	}
	if !target.LastCheck.IsZero() {
		result.Latency = fmt.Sprintf("%d ms", target.LastLatency.Milliseconds())
		result.LastCheck = inWords(now.Sub(target.LastCheck)) + " ago"
		if !live {
			// "A minute ago" would be wrong as soon as the file is read later.
			result.LastCheck = target.LastCheck.UTC().Format("at 15:04 UTC on 2 January")
		}
		result.SuccessRate = fmt.Sprintf("%.0f%% of the last %d checks succeeded", target.SuccessRate()*100, len(target.History))
	}
	for _, point := range target.History {
		bar := pageBar{Kind: "good"}
		if !point.OK {
			bar.Kind = "bad"
		} else if point.Slow {
			bar.Kind = "slow"
		}
		bar.Title = fmt.Sprintf("%s: %s, %d ms", point.At.UTC().Format("15:04:05"),
			map[string]string{"good": "ok", "slow": "slow", "bad": "failed"}[bar.Kind], point.Latency.Milliseconds())
		result.Bars = append(result.Bars, bar)
	}
	return result
}

// inWords writes a duration with its two largest units, such as "1h 30m".
func inWords(d time.Duration) string {
	d = max(d, 0)
	days, hours, minutes := int(d/(24*time.Hour)), int(d.Hours())%24, int(d.Minutes())%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%dm", minutes)
	default:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
}
