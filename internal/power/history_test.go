package power

import (
	"testing"
	"time"

	"github.com/kvasbo/tellulf-v9/internal/tz"
)

func osloAt(d, h, m, s int) time.Time { return time.Date(2026, 10, d, h, m, s, 0, tz.Oslo) }

func usages(u []Usage) map[int]float64 {
	out := map[int]float64{}
	for _, x := range u {
		out[x.Start.Hour()] = x.Consumption
	}
	return out
}

// Every hour the total enters is marked; an hour's use is the difference to
// the next mark, and the hour now runs to the latest total.
func TestLiveHoursAtBoundaries(t *testing.T) {
	var l liveHours
	l.addCounter(osloAt(27, 9, 40, 0), 0) // the day's first reading: 09 from here
	l.addCounter(osloAt(27, 9, 59, 55), 1)
	l.addCounter(osloAt(27, 10, 0, 5), 1.1) // marks 10:00 at 1
	l.addCounter(osloAt(27, 10, 59, 58), 3)
	l.addCounter(osloAt(27, 11, 0, 2), 3.2) // marks 11:00 at 3
	l.addCounter(osloAt(27, 11, 20, 0), 4.5)

	got := usages(l.hours(osloAt(27, 11, 20, 1)))
	if len(got) != 3 || !near(got[9], 1) || !near(got[10], 2) || !near(got[11], 1.5) {
		t.Errorf("got %v, want 09: 1, 10: 2, 11: 1.5", got)
	}
}

// The total starts over each day, so yesterday's hours are gone.
func TestLiveHoursAtMidnight(t *testing.T) {
	var l liveHours
	l.addCounter(osloAt(26, 23, 59, 58), 32)
	l.addCounter(osloAt(27, 0, 0, 2), 0)
	l.addCounter(osloAt(27, 0, 45, 0), 0.8)

	got := usages(l.hours(osloAt(27, 0, 45, 0)))
	if len(got) != 1 || !near(got[0], 0.8) {
		t.Errorf("got %v, want just 00 with 0.8", got)
	}
	if got := l.hours(osloAt(28, 9, 0, 0)); got != nil {
		t.Errorf("a day without measurements has no hours, got %v", got)
	}
}

// The history wins where it has an hour; the live feed fills the hours it
// hasn't caught up with. Other days are dropped.
func TestMergeHours(t *testing.T) {
	now := osloAt(27, 11, 30, 0)
	history := []Usage{
		{Start: osloAt(26, 23, 0, 0), Consumption: 9},
		{Start: osloAt(27, 8, 0, 0), Consumption: 1},
		{Start: osloAt(27, 9, 0, 0), Consumption: 2},
	}
	// The live feed's times are in another zone than the history's.
	live := []Usage{
		{Start: osloAt(27, 9, 0, 0).UTC(), Consumption: 2.5},
		{Start: osloAt(27, 10, 0, 0), Consumption: 3},
		{Start: osloAt(27, 11, 0, 0), Consumption: 0.5},
	}
	got := mergeHours(history, live, now)
	want := []float64{1, 2, 3, 0.5}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, u := range got {
		if u.Start.Hour() != 8+i || !near(u.Consumption, want[i]) {
			t.Errorf("hour %d: got %+v, want %v at %d", i, u, want[i], 8+i)
		}
	}
}

func TestDayTotals(t *testing.T) {
	hours := []Usage{
		{Start: osloAt(1, 0, 0, 0), Consumption: 1},
		{Start: osloAt(1, 23, 0, 0), Consumption: 2},
		{Start: osloAt(2, 0, 0, 0), Consumption: 4},
	}
	got := dayTotals(hours)
	if len(got) != 2 || !got[0].Start.Equal(osloAt(1, 0, 0, 0)) || got[0].Consumption != 3 ||
		!got[1].Start.Equal(osloAt(2, 0, 0, 0)) || got[1].Consumption != 4 {
		t.Errorf("got %+v", got)
	}
}
