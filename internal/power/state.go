package power

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// The meters' hourly readings are kept in one JSON file in the state
// directory: a place without another history (the cabin) only knows its
// month from them, so a restart mustn't lose them. Saved after every new
// reading, once an hour per place.

const stateFile = "power.json"

type state map[Place][]reading

// load reads the saved readings. A missing file is a first start; an
// unreadable one is left alone and overwritten by the next save.
func (p *Power) load(now time.Time) {
	b, err := os.ReadFile(p.statePath)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var s state
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil {
		slog.Warn("power: could not read the saved meter readings", "path", p.statePath, "err", err)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for pl, rs := range s {
		if m := p.meters[pl]; m != nil {
			m.setReadings(rs, now)
		}
	}
	slog.Info("power: loaded the saved meter readings", "path", p.statePath)
}

// save writes the readings to a temporary file and renames it into place, so
// the file is never half written. A failure is logged; the next reading
// tries again.
func (p *Power) save() {
	if p.statePath == "" {
		return
	}
	p.saveMu.Lock() // so an older snapshot can't land after a newer one
	defer p.saveMu.Unlock()
	p.mu.RLock()
	s := state{}
	for pl, m := range p.meters {
		s[pl] = m.readings
	}
	b, err := json.MarshalIndent(s, "", "  ")
	p.mu.RUnlock()
	if err == nil {
		err = writeFile(p.statePath, b)
	}
	if err != nil {
		slog.Warn("power: could not save the meter readings", "path", p.statePath, "err", err)
	}
}

func writeFile(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".power-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // a no-op once renamed
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
