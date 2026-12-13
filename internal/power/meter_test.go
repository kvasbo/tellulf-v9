package power

import (
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// patched is a frame with some of its bytes replaced (pairs of old and new,
// in hex) and its check sum worked out again.
func patched(t *testing.T, frame string, pairs ...string) []byte {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(frame, pairs[i]) {
			t.Fatalf("%s isn't in the frame", pairs[i])
		}
		frame = strings.Replace(frame, pairs[i], pairs[i+1], 1)
	}
	b, err := hex.DecodeString(frame)
	if err != nil {
		t.Fatal(err)
	}
	f := b[1 : len(b)-1]
	crc := uint16(0xffff) // CRC-16/X-25
	for _, c := range f[:len(f)-2] {
		crc ^= uint16(c)
		for range 8 {
			if crc&1 != 0 {
				crc = crc>>1 ^ 0x8408
			} else {
				crc >>= 1
			}
		}
	}
	binary.LittleEndian.PutUint16(f[len(f)-2:], ^crc)
	return b
}

// The cabin's solar panels: export shows as negative power and is counted as
// production, and frames with import alone keep the last export.
func TestHANProduction(t *testing.T) {
	p := testPower()
	sunny := patched(t, cabinList2,
		"0100010700ff06000008ef", "0100010700ff0600000000", // import 0 W
		"0100020700ff0600000000", "0100020700ff06000005dc") // export 1500 W
	now := nov(26, 12, 0)
	p.han(Cabin, sunny, now)
	p.han(Cabin, sunny, now.Add(10*time.Second))
	d := p.Data(Cabin, now.Add(10*time.Second))
	if d.CurrentPower != -1500 || d.MaxPowerProduction != 1500 || d.AccumulatedConsumption != 0 {
		t.Errorf("got %+v", d)
	}
	if want := 1500.0 * 10 / 3600 / 1000; !near(d.AccumulatedProduction, want) {
		t.Errorf("produced %v kWh, want %v", d.AccumulatedProduction, want)
	}
	p.han(Cabin, list1, now.Add(12*time.Second))
	if got := p.Data(Cabin, now.Add(12*time.Second)).CurrentPower; got != list1Watts-1500 {
		t.Errorf("got %v W, want %v", got, list1Watts-1500)
	}
}

// The cabin has no history but its meter's hourly readings: the hours between
// them, spread evenly across a gap, make the month.
func TestCabinMonthFromMeterReadings(t *testing.T) {
	p := testPower()
	p.norgespris.CabinCap = 100
	pricesFor(p, nov(1, 0, 0), nov(26, 0, 0), 2)
	now := nov(26, 13, 30)
	m := p.meters[Cabin]
	m.record(reading{At: nov(1, 0, 0), KWh: 1000}, now)
	m.record(reading{At: nov(26, 0, 0), KWh: 1100}, now) // Tellulf was away: 600 hours
	m.record(reading{At: nov(26, 12, 0), KWh: 1112}, now)
	m.record(reading{At: nov(26, 13, 0), KWh: 1114}, now)

	d := p.Data(Cabin, now)
	if !d.MonthKnown || !near(d.MonthlyConsumption, 114) {
		t.Errorf("month %v kWh, known %v", d.MonthlyConsumption, d.MonthKnown)
	}
	if !near(d.AccumulatedConsumption, 14) || !d.TodayUntil.Equal(nov(26, 13, 0)) {
		t.Errorf("today %v kWh until %v", d.AccumulatedConsumption, d.TodayUntil)
	}
	// 100 kWh before today fill the cap; today's 14 are at spot.
	if !near(d.AccumulatedCost, 28) || !near(d.MonthlyCost, 50+28) {
		t.Errorf("cost today %v, month %v", d.AccumulatedCost, d.MonthlyCost)
	}
	det := p.Details(Cabin, now)
	if len(det.Days) != 25 || !near(det.Days[0].Consumption, 4) || len(det.Hours) != 13 || det.Hours[12].Consumption != 2 {
		t.Errorf("%d days (first %+v), hours %+v", len(det.Days), det.Days[0], det.Hours)
	}

	// The hourly frame records the register for the hour it comes in.
	p.han(Cabin, list3, nov(26, 15, 0).Add(10*time.Second))
	if last := m.readings[len(m.readings)-1]; !last.At.Equal(nov(26, 15, 0)) || !near(last.KWh, list3KWh) {
		t.Errorf("last reading %+v", last)
	}

	// In a new month, only the reading at its start is kept.
	dec1 := time.Date(2026, 12, 1, 0, 0, 0, 0, nov(1, 0, 0).Location())
	m.record(reading{At: dec1, KWh: 1200}, dec1.Add(10*time.Second))
	if len(m.readings) != 1 || !m.monthKnown(dec1) || len(m.hours) != 0 {
		t.Errorf("readings %+v, hours %+v", m.readings, m.hours)
	}
}

// Without a reading at the month's start, the month isn't known.
func TestCabinMonthUnknownWithoutItsStart(t *testing.T) {
	p := testPower()
	now := nov(26, 13, 30)
	p.meters[Cabin].record(reading{At: nov(26, 12, 0), KWh: 1112}, now)
	p.meters[Cabin].record(reading{At: nov(26, 13, 0), KWh: 1114}, now)
	if d := p.Data(Cabin, now); d.MonthKnown || !near(d.MonthlyConsumption, 2) {
		t.Errorf("month %v kWh, known %v", d.MonthlyConsumption, d.MonthKnown)
	}
}

// A reader that went quiet before the month began doesn't make the month
// known as nothing used.
func TestCabinMonthUnknownAfterTheReaderStopped(t *testing.T) {
	p := testPower()
	m := p.meters[Cabin]
	m.record(reading{At: nov(1, 0, 0), KWh: 1000}, nov(28, 12, 0))
	m.record(reading{At: nov(28, 12, 0), KWh: 1100}, nov(28, 12, 0))
	dec10 := time.Date(2026, 12, 10, 12, 0, 0, 0, nov(1, 0, 0).Location())
	if d := p.Data(Cabin, dec10); d.MonthKnown {
		t.Errorf("month known with %v kWh", d.MonthlyConsumption)
	}
}

// The hourly frame belongs to the hour nearest it, so a clock a few seconds
// behind the meter's doesn't put it in the hour before.
func TestHourlyReadingWithAClockBehind(t *testing.T) {
	p := testPower()
	p.han(Cabin, list3, nov(26, 14, 59).Add(55*time.Second))
	if rs := p.meters[Cabin].readings; len(rs) != 1 || !rs[0].At.Equal(nov(26, 15, 0)) {
		t.Errorf("readings %+v", rs)
	}
}

// The readings are saved with every new one and read at start.
func TestMeterReadingsSurviveARestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Hour).Add(10 * time.Second) // as the hourly frame comes
	p := New(Config{StateDir: dir})
	p.han(Cabin, list3, now)
	if _, err := os.Stat(filepath.Join(dir, stateFile)); err != nil {
		t.Fatal(err)
	}
	again := New(Config{StateDir: dir})
	rs := again.meters[Cabin].readings
	if len(rs) != 1 || !rs[0].At.Equal(now.Truncate(time.Hour)) || !near(rs[0].KWh, list3KWh) || len(again.meters[Home].readings) != 0 {
		t.Errorf("readings %+v", again.meters)
	}
}
