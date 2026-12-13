// Tellulf: a home status display showing weather, calendars, metro
// departures and power usage, rendered on the server and kept live over SSE.
package main

import (
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"github.com/kvasbo/tellulf-v9/internal/calendar"
	"github.com/kvasbo/tellulf-v9/internal/claude"
	"github.com/kvasbo/tellulf-v9/internal/elvia"
	"github.com/kvasbo/tellulf-v9/internal/entur"
	"github.com/kvasbo/tellulf-v9/internal/mode"
	"github.com/kvasbo/tellulf-v9/internal/power"
	"github.com/kvasbo/tellulf-v9/internal/smarthouse"
	"github.com/kvasbo/tellulf-v9/internal/spond"
	"github.com/kvasbo/tellulf-v9/internal/spotpris"
	"github.com/kvasbo/tellulf-v9/internal/weather"
	"github.com/kvasbo/tellulf-v9/internal/web"
)

//go:embed static public
var embedded embed.FS

func main() {
	// Routine fetches log at debug level; TELLULF_DEBUG=1 shows them.
	level := slog.LevelInfo
	if os.Getenv("TELLULF_DEBUG") != "" {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})))
	loadDotEnv()
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	src := web.Sources{
		Weather: weather.New(),
		Entur:   entur.New(),
	}
	var wg sync.WaitGroup
	wg.Go(func() { src.Weather.Run(ctx) })
	wg.Go(func() { src.Entur.Run(ctx) })

	if cal, err := newCalendar(ctx); err != nil {
		slog.Warn("calendar disabled", "reason", err)
	} else {
		src.Calendar = cal
		wg.Go(func() { cal.Run(ctx) })
	}

	// Spond adds to the calendar, so it needs one. See internal/spond for how
	// to remove it.
	switch email, password := os.Getenv("SPOND_EMAIL"), os.Getenv("SPOND_PASSWORD"); {
	case email == "" || password == "":
		slog.Warn("Spond disabled", "reason", "SPOND_EMAIL and SPOND_PASSWORD must both be set")
	case src.Calendar == nil:
		slog.Warn("Spond disabled", "reason", "the calendar is disabled")
	default:
		s := spond.New(spond.Config{Email: email, Password: password})
		src.Calendar.Extend = s.Extend
		wg.Go(func() { s.Run(ctx) })
	}

	p := power.New(powerConfig())
	src.Power = p
	wg.Go(func() { p.Run(ctx) })

	if host := os.Getenv("MQTT_HOST"); host == "" {
		slog.Warn("sensors and live power disabled", "reason", "MQTT_HOST is not set")
	} else {
		sh := smarthouse.New()
		// The live power and the meter readings, from the Tibber Pulses.
		sh.OnHAN(smarthouse.HANHome, func(b []byte) { p.HAN(power.Home, b) })
		sh.OnHAN(smarthouse.HANCabin, func(b []byte) { p.HAN(power.Cabin, b) })
		if err := sh.Connect(smarthouse.Config{Host: host, User: os.Getenv("MQTT_USER"), Password: os.Getenv("MQTT_PASS")}); err != nil {
			return err
		}
		defer sh.Close()
		src.Smarthouse = sh
	}

	if key := os.Getenv("ANTHROPIC_API_KEY"); key == "" {
		slog.Warn("Claude disabled", "reason", "ANTHROPIC_API_KEY is not set")
	} else {
		cfg := claude.Config{
			APIKey:   key,
			Model:    os.Getenv("TELLULF_CLAUDE_MODEL"),
			StateDir: os.Getenv("TELLULF_STATE_DIR"),
		}
		c := claude.New(cfg, claude.Sources{
			Calendar: func() calendar.Snapshot {
				if src.Calendar == nil {
					return calendar.Snapshot{}
				}
				return src.Calendar.Snapshot()
			},
			Hourly: func(now time.Time) []weather.Hourly { return src.Weather.HourlyForecasts(weather.Oslo, now) },
			Daily:  src.Weather.DailyForecasts,
		})
		src.Claude = c
		wg.Go(func() { c.Run(ctx) })
	}

	// TELLULF_DEV=1 serves static files straight from disk, so CSS and
	// JavaScript edits show up on reload without rebuilding.
	var assets fs.FS = embedded
	if os.Getenv("TELLULF_DEV") != "" {
		assets = os.DirFS(".")
		slog.Info("dev mode: serving static files from disk")
	}
	server := web.New(src, assets, modeTimeout())
	wg.Go(func() { server.Publish(ctx) })

	port := os.Getenv("EXPOSE_PORT")
	if port == "" {
		port = "3000"
	}
	httpServer := &http.Server{
		Addr:              ":" + port,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Requests inherit ctx, so open SSE streams end on shutdown.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		httpServer.Shutdown(shutdownCtx)
	}()

	slog.Info("Tellulf running", "port", port)
	if err := httpServer.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	wg.Wait()
	slog.Info("stopped")
	return nil
}

// loadDotEnv reads .env from the working directory. Variables already set
// in the environment win, so Docker/compose settings are never overridden.
// A missing file is fine.
func loadDotEnv() {
	err := godotenv.Load()
	switch {
	case err == nil:
		slog.Info("loaded .env")
	case !errors.Is(err, fs.ErrNotExist):
		slog.Warn("could not read .env", "err", err)
	}
}

// modeTimeout reads TELLULF_MODE_TIMEOUT: how long a page other than the
// overview stays up before the screen goes back to it, as a Go duration
// ("90s", "5m") or plain seconds; 0 keeps it for good. Two minutes when
// unset or unreadable.
func modeTimeout() time.Duration {
	v := os.Getenv("TELLULF_MODE_TIMEOUT")
	if v == "" {
		return mode.DefaultTimeout
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		secs, serr := strconv.Atoi(v)
		if serr != nil {
			slog.Warn("TELLULF_MODE_TIMEOUT is not a duration; using the default", "value", v, "default", mode.DefaultTimeout)
			return mode.DefaultTimeout
		}
		d = time.Duration(secs) * time.Second
	}
	if d <= 0 {
		slog.Info("mode timeout: none, pages stay until the mode changes")
		return 0
	}
	slog.Info("mode timeout", "after", d)
	return d
}

func newCalendar(ctx context.Context) (*calendar.Calendar, error) {
	cfg := calendar.Config{
		Felles:       os.Getenv("CAL_ID_FELLES"),
		Audun:        os.Getenv("CAL_ID_AUDUN"),
		Barneuker:    os.Getenv("CAL_ID_BARNEUKER"),
		Bursdag:      os.Getenv("CAL_ID_BURSDAG"),
		Middag:       os.Getenv("CAL_ID_MIDDAG"),
		Kindergarden: os.Getenv("CAL_ID_KINDERGARDEN"),
	}
	if cfg == (calendar.Config{}) {
		return nil, errors.New("no CAL_ID_* variables are set")
	}
	encoded := os.Getenv("GOOGLE_KEY_B64")
	if encoded == "" {
		return nil, errors.New("GOOGLE_KEY_B64 is not set")
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, errors.New("GOOGLE_KEY_B64 is not valid base64")
	}
	return calendar.New(ctx, cfg, key)
}

// powerConfig: Elvia for the home's hours, and spot prices (no key) for both
// places. The rest comes from the HAN readers over MQTT, and the meter
// readings are kept in the state directory.
func powerConfig() power.Config {
	cfg := power.Config{
		Prices:   spotpris.New("NO1"), // home and cabin are both in NO1
		StateDir: os.Getenv("TELLULF_STATE_DIR"),
	}
	if token := os.Getenv("ELVIA_TOKEN"); token != "" {
		cfg.Elvia = elvia.New(token)
	} else {
		slog.Warn("the home's hours from Elvia disabled", "reason", "ELVIA_TOKEN is not set")
	}
	if cfg.StateDir == "" {
		slog.Warn("the meter readings won't survive a restart", "reason", "TELLULF_STATE_DIR is not set")
	}
	return cfg
}
