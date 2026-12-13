package power

import (
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/kvasbo/tellulf-v9/internal/han"
	"github.com/kvasbo/tellulf-v9/internal/tz"
)

// hanGap: the energy between two readings is only counted when they are this
// close. Across a longer gap the power in between is unknown.
const hanGap = time.Minute

// meter is a place's state from its HAN reader.
type meter struct {
	last      time.Time // the latest reading
	power     float64   // W imported in it
	export    float64   // W exported, from the latest frame that had it
	today     float64   // kWh imported today, counted since the first reading
	produced  float64   // kWh exported today, likewise
	min, max  float64   // W today, import minus export
	maxExport float64   // W today

	// The import register at the start of each hour it was read, sorted:
	// the latest at or before the month's start, and those since.
	readings []reading
	hours    []Usage // the hours between the readings
}

// reading is the meter's import register at the start of an hour.
type reading struct {
	At  time.Time `json:"at"`
	KWh float64   `json:"kwh"`
}

// HAN takes a message from pl's HAN reader (a Tibber Pulse publishing to
// MQTT). Messages that aren't meter frames, like the Pulse's status, are
// skipped.
func (p *Power) HAN(pl Place, payload []byte) {
	p.han(pl, payload, time.Now())
}

func (p *Power) han(pl Place, payload []byte, now time.Time) {
	r, err := han.Decode(payload)
	if errors.Is(err, han.ErrNotFrame) {
		return
	}
	if err != nil {
		slog.Debug("HAN frame skipped", "place", pl, "err", err)
		return
	}
	w, ok := r[han.ActivePowerImport]
	if !ok {
		return
	}
	p.mu.Lock()
	m := p.meters[pl]
	// Export only comes every 10 seconds; the frames between have import alone.
	export := m.export
	if e, ok := r[han.ActivePowerExport]; ok {
		export = e
	}
	net := w - export
	if !tz.SameDay(m.last, now) {
		m.today, m.produced = 0, 0
		m.min, m.max, m.maxExport = net, net, export
	} else if gap := now.Sub(m.last); gap < hanGap {
		m.today += m.power * gap.Hours() / 1000
		m.produced += m.export * gap.Hours() / 1000
	}
	m.min, m.max, m.maxExport = min(m.min, net), max(m.max, net), max(m.maxExport, export)
	m.last, m.power, m.export = now, w, export
	p.marks[pl].addCounter(now, m.today)
	p.live[pl] = PowerData{
		Timestamp:              now,
		AccumulatedConsumption: m.today,
		AccumulatedProduction:  m.produced,
		CurrentPower:           net,
		MinPower:               m.min,
		MaxPower:               m.max,
		MaxPowerProduction:     m.maxExport,
	}
	// Once an hour, just after it starts, the frame has the registers too.
	wh, hourly := r[han.ActiveEnergyImport]
	if hourly {
		// Rounded, not truncated: the frame comes ten seconds into the hour,
		// and a clock a little behind the meter's mustn't put it in the hour
		// before. Oslo's offset is whole hours.
		m.record(reading{At: now.Round(time.Hour), KWh: wh / 1000}, now)
	}
	p.mu.Unlock()
	if hourly {
		p.save()
	}
}

// record adds a reading, or replaces the one for its hour.
func (m *meter) record(r reading, now time.Time) {
	i, found := slices.BinarySearchFunc(m.readings, r.At, func(x reading, t time.Time) int { return x.At.Compare(t) })
	if found {
		m.readings[i] = r
	} else {
		m.readings = slices.Insert(m.readings, i, r)
	}
	m.setReadings(m.readings, now)
}

// setReadings keeps the readings this month needs and works out the hours.
func (m *meter) setReadings(rs []reading, now time.Time) {
	start := startOfMonth(now)
	keep := 0
	for i, r := range rs {
		if !r.At.After(start) {
			keep = i
		}
	}
	m.readings = rs[keep:]
	m.hours = meterHours(m.readings)
}

// monthKnown says whether the readings cover the month from its start: one
// at or before it, and one since. With only the first (a reader gone quiet
// before the month began), the month would show as nothing used.
func (m *meter) monthKnown(now time.Time) bool {
	start := startOfMonth(now)
	n := len(m.readings)
	return n > 0 && !m.readings[0].At.After(start) && !m.readings[n-1].At.Before(start)
}

// meterHours is the energy between each two readings, spread evenly over the
// hours between them: exact for back-to-back readings, and a fair guess
// across a gap, where the total is still right.
func meterHours(rs []reading) []Usage {
	var out []Usage
	for i := 1; i < len(rs); i++ {
		a, b := rs[i-1], rs[i]
		n := int(b.At.Sub(a.At) / time.Hour)
		each := max(0, b.KWh-a.KWh) / float64(n)
		for k := range n {
			out = append(out, Usage{Start: a.At.Add(time.Duration(k) * time.Hour).In(tz.Oslo), Consumption: each})
		}
	}
	return out
}
