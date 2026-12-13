package power

import (
	"maps"
	"slices"
	"time"

	"github.com/kvasbo/tellulf-v9/internal/tz"
)

// liveHours turns the HAN reader's running total into hourly consumption:
// it marks the total at every hour boundary it sees. The history has
// today's hours too, but an hour or so late; these fill the gap.
type liveHours struct {
	marks   map[time.Time]float64 // hour start → today's total then, kWh
	last    time.Time             // the latest measurement
	lastAcc float64               // and today's total in it
}

// addCounter records today's total (kWh since the day's first reading)
// taken at now. The total doesn't grow across gaps in the readings (the
// reader only counts between close ones), so every hour it enters is
// marked, also after a gap, and the hour of the day's first reading from
// that reading on.
func (l *liveHours) addCounter(now time.Time, acc float64) {
	if !tz.SameDay(l.last, now) {
		l.marks, l.lastAcc = map[time.Time]float64{}, acc
	}
	hour := now.Truncate(time.Hour) // Oslo's offset is whole hours
	if _, ok := l.marks[hour]; !ok {
		l.marks[hour] = l.lastAcc
	}
	l.last, l.lastAcc = now, acc
}

// hours is the consumption in each hour today with a mark at its start:
// up to the next mark, or for the hour now, up to the latest total.
func (l *liveHours) hours(now time.Time) []Usage {
	if l == nil || !tz.SameDay(l.last, now) {
		return nil
	}
	var out []Usage
	for _, start := range slices.SortedFunc(maps.Keys(l.marks), time.Time.Compare) {
		end, ok := l.marks[start.Add(time.Hour)]
		if !ok {
			if !start.Equal(l.last.Truncate(time.Hour)) {
				continue // the feed dropped before the hour ended
			}
			end = l.lastAcc
		}
		out = append(out, Usage{Start: start, Consumption: max(0, end-l.marks[start])})
	}
	return out
}

// mergeHours combines today's hours from the history with those measured
// live. The history wins where both have an hour; hours from another day
// are dropped.
func mergeHours(history, live []Usage, now time.Time) []Usage {
	var out []Usage
	for _, u := range union(live, history) {
		if tz.SameDay(u.Start, now) {
			out = append(out, u)
		}
	}
	return out
}

// union combines lists of hours, in order; a later list wins where two
// have an hour. Hours are matched by Unix time, since the sources' times
// carry their own zones.
func union(lists ...[]Usage) []Usage {
	byHour := map[int64]float64{}
	for _, list := range lists {
		for _, u := range list {
			byHour[u.Start.Unix()] = u.Consumption
		}
	}
	out := make([]Usage, 0, len(byHour))
	for _, start := range slices.Sorted(maps.Keys(byHour)) {
		out = append(out, Usage{Start: time.Unix(start, 0).In(tz.Oslo), Consumption: byHour[start]})
	}
	return out
}

// dayTotals sums hours (in order) into one Usage per Oslo day.
func dayTotals(hours []Usage) []Usage {
	var out []Usage
	for _, h := range hours {
		day := tz.StartOfDay(h.Start)
		if n := len(out); n > 0 && out[n-1].Start.Equal(day) {
			out[n-1].Consumption += h.Consumption
			continue
		}
		out = append(out, Usage{Start: day, Consumption: h.Consumption})
	}
	return out
}
