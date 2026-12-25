package web

import (
	"fmt"
	"math"
	"strconv"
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
	Reading     string // the last answer, in the middle of the dial
	Unit        string
	Spoken      string // the dial for someone who cannot see it
	LastCheck   string
	SuccessRate string
	Marks       []pageMark
}

// pageMark is one check on a target's dial. A dial has as many marks as a clock,
// which is as many checks as the board keeps.
type pageMark struct {
	Kind  string // good, slow, bad or none
	Angle int    // degrees clockwise from the top, where the newest check is
	Inner int    // how near the middle the mark ends: a slower answer gets a longer one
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
	result.Marks = marks(target.History)
	result.Reading, result.Unit, result.Spoken = "–", "no check yet", "No checks yet"
	if len(target.History) == 0 {
		return result
	}

	// Not LastCheck and LastLatency, which start empty after a restart.
	last := target.History[len(target.History)-1]
	result.LastCheck = inWords(now.Sub(last.At)) + " ago"
	if !live {
		// "A minute ago" would be wrong as soon as the file is read later.
		result.LastCheck = last.At.UTC().Format("at 15:04 UTC on 2 January")
	}
	result.Reading, result.Unit = "failed", "last check"
	if last.OK {
		result.Reading, result.Unit = latencyInWords(last.Latency)
	}
	result.SuccessRate = successRate(target)
	result.Spoken = fmt.Sprintf("Last check: %s %s. %s.", result.Reading, result.Unit, result.SuccessRate)
	if !last.OK {
		result.Spoken = fmt.Sprintf("Last check failed. %s.", result.SuccessRate)
	}
	return result
}

// successRate rounds down: 100% has to mean that nothing failed.
func successRate(target status.Target) string {
	percent := int(target.SuccessRate()*100 + 1e-9) // 0.29 * 100 is a little less than 29
	return fmt.Sprintf("%d%% of the last %d checks succeeded", percent, len(target.History))
}

func marks(history []status.Point) []pageMark {
	result := make([]pageMark, status.HistoryLength)
	for back := range result {
		mark := pageMark{Kind: "none", Angle: -back * 360 / status.HistoryLength, Inner: outer - shortest}
		if back < len(history) {
			point := history[len(history)-1-back]
			mark.Kind = "good"
			word := "ok"
			if !point.OK {
				mark.Kind, word = "bad", "failed"
			} else if point.Slow {
				mark.Kind, word = "slow", "slow"
			}
			mark.Inner = outer - markLength(point.Latency)
			mark.Title = fmt.Sprintf("%s: %s, %d ms", point.At.UTC().Format("2 Jan 15:04:05"), word, point.Latency.Milliseconds())
		}
		result[back] = mark
	}
	return result
}

// Where marks start on the dial, and how long they are, in the units of the drawing.
const (
	outer    = 92
	shortest = 6
	longest  = 34
)

// markLength grows with every tenfold: 10 ms is the shortest mark and 10 s the longest.
// That way 50 ms and 5 s can share a dial, and two dials can be compared.
func markLength(latency time.Duration) int {
	tenfolds := math.Log10(max(float64(latency)/float64(10*time.Millisecond), 1))
	return shortest + int(math.Round((longest-shortest)*min(tenfolds/3, 1)))
}

func latencyInWords(latency time.Duration) (number, unit string) {
	if latency < 10*time.Second {
		return strconv.FormatInt(latency.Milliseconds(), 10), "ms"
	}
	return strconv.Itoa(int(latency.Seconds())), "seconds"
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
