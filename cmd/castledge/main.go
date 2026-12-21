// Command castledge streams local media to Samsung and LG smart TVs.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/orlandoburli/castledge/internal/app"
	"github.com/orlandoburli/castledge/internal/config"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	// A leading flag means "run the server", not a subcommand: the
	// server is the default, and its flags must work without a verb.
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return runServe(ctx, args)
	}

	switch args[0] {
	case "devices":
		return runDevices(ctx, args[1:])
	case "cast":
		return runCast(ctx, args[1:])
	case "status":
		return runStatus(ctx, args[1:])
	case "pause":
		return runTransport(ctx, args[1:], "pause")
	case "play":
		return runTransport(ctx, args[1:], "play")
	case "stop":
		return runTransport(ctx, args[1:], "stop")
	case "seek":
		return runSeek(ctx, args[1:])
	case "doctor":
		return runDoctor(ctx, args[1:])
	case "scan":
		return runScan(ctx, args[1:])
	case "version":
		printVersion()
		return nil
	case "help", "-h", "--help":
		usage()
		return nil
	default:
		usage()
		return fmt.Errorf("unknown command %q", args[0])
	}
}

// flagSet is a tiny argument parser.
//
// The standard library's flag package would work, but it prints its own
// usage text and does not support a subcommand structure cleanly.
type flagSet struct {
	values map[string]string
	bools  map[string]bool
	rest   []string
}

func parseFlags(args []string, boolFlags map[string]bool) *flagSet {
	fs := &flagSet{values: map[string]string{}, bools: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			fs.rest = append(fs.rest, a)
			continue
		}
		name := strings.TrimPrefix(a, "--")
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			fs.values[name[:eq]] = name[eq+1:]
			continue
		}
		if boolFlags[name] {
			fs.bools[name] = true
			continue
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			fs.values[name] = args[i+1]
			i++
			continue
		}
		// A flag with no value is treated as boolean.
		fs.bools[name] = true
	}
	return fs
}

func (f *flagSet) str(name, def string) string {
	if v, ok := f.values[name]; ok {
		return v
	}
	return def
}

func (f *flagSet) bool(name string) bool {
	return f.bools[name]
}

func (f *flagSet) arg(n int) string {
	if n < len(f.rest) {
		return f.rest[n]
	}
	return ""
}

// logger builds the application logger.
func logger(level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))
}

// runDoctor runs the preflight and exits non-zero if something is wrong.
//
// The exit code lets a script or a first-run wizard gate on the result.
func runDoctor(ctx context.Context, args []string) error {
	fs := parseFlags(args, map[string]bool{"json": true})
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	applyFlags(&cfg, fs)

	a, err := app.New(app.Options{Config: cfg, Logger: logger("warn")})
	if err != nil {
		return err
	}
	if err := a.Start(ctx); err != nil {
		// A discovery failure is one of the things the doctor reports,
		// so carry on rather than aborting.
		_ = err
	}
	defer a.Shutdown()

	report := a.Doctor(ctx)
	if fs.bool("json") {
		if err := printJSON(map[string]any{
			"checks": report.Checks,
			"ok":     report.OK(),
		}); err != nil {
			return err
		}
	} else {
		fmt.Print(report.Format())
	}
	if report.Failures() > 0 {
		os.Exit(9)
	}
	return nil
}

func runServe(ctx context.Context, args []string) error {
	fs := parseFlags(args, map[string]bool{})

	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	applyFlags(&cfg, fs)
	if err != nil {
		return err
	}
	log := logger(cfg.Log.Level)

	a, err := app.New(app.Options{Config: cfg, Logger: log})
	if err != nil {
		return err
	}
	if err := a.Start(ctx); err != nil {
		return err
	}
	defer a.Shutdown()

	fmt.Printf("Castledge is running.\n")
	fmt.Printf("  Web UI:    %s\n", a.WebURL())
	fmt.Printf("  Media URL: %s\n", a.MediaBaseURL())
	fmt.Printf("  Devices:   %d found\n", a.DeviceCount())
	fmt.Printf("\nPress Ctrl+C to stop.\n")

	<-ctx.Done()
	return nil
}

func runDevices(ctx context.Context, args []string) error {
	fs := parseFlags(args, map[string]bool{"json": true, "timeout": false})
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	applyFlags(&cfg, fs)
	log := logger(cfg.Log.Level)
	if fs.bool("json") {
		log = logger("error")
	}

	timeout := 5 * time.Second
	if v := fs.str("timeout", ""); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			timeout = d
		}
	}

	a, err := app.New(app.Options{Config: cfg, Logger: log})
	if err != nil {
		return err
	}
	if err := a.Start(ctx); err != nil {
		return err
	}
	defer a.Shutdown()

	searchCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	a.Search(searchCtx)

	devices := a.Devices()

	if fs.bool("json") {
		return printJSON(map[string]any{"devices": devices})
	}

	if len(devices) == 0 {
		fmt.Println("No devices found.")
		fmt.Println()
		fmt.Println("If you have a Samsung TV, note that Samsung TVs do not answer SSDP")
		fmt.Println("searches - they only broadcast NOTIFY messages. Turn the TV on and")
		fmt.Println("wait, or add it manually with --device <url>.")
		return nil
	}

	fmt.Printf("%-24s %-14s %-16s %-8s %s\n", "NAME", "MANUFACTURER", "ADDRESS", "PROTOCOL", "STATE")
	for _, d := range devices {
		addr := d.Address
		if d.Port != 0 {
			addr = fmt.Sprintf("%s:%d", d.Address, d.Port)
		}
		protocols := make([]string, 0, len(d.Protocols))
		for _, p := range d.Protocols {
			protocols = append(protocols, string(p))
		}
		fmt.Printf("%-24s %-14s %-16s %-8s %s\n",
			truncate(d.Name, 24), truncate(d.Manufacturer, 14), addr,
			strings.Join(protocols, ","), d.State)
	}
	return nil
}

func runCast(ctx context.Context, args []string) error {
	fs := parseFlags(args, map[string]bool{"json": true})
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	applyFlags(&cfg, fs)
	log := logger(cfg.Log.Level)

	path := fs.arg(0)
	if path == "" {
		return fmt.Errorf("cast needs a file path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err != nil {
		return fmt.Errorf("cannot play %s: %w", path, err)
	}

	a, err := app.New(app.Options{Config: cfg, Logger: log})
	if err != nil {
		return err
	}
	if err := a.Start(ctx); err != nil {
		return err
	}
	defer a.Shutdown()

	searchCtx, cancel := context.WithTimeout(ctx, discoveryTimeout(fs))
	defer cancel()
	a.Search(searchCtx)

	deviceName := fs.str("device", "")
	devices := a.Devices()
	if len(devices) == 0 {
		return fmt.Errorf("no devices found")
	}

	target, ok := pickDevice(devices, deviceName)
	if !ok {
		return fmt.Errorf("no device matching %q", deviceName)
	}

	fmt.Printf("Casting %s\n", filepath.Base(abs))
	fmt.Printf("  to:    %s\n", target.Name)
	fmt.Printf("  via:   %s\n", target.Protocol)
	fmt.Println()

	if err := a.Cast(ctx, target.ID, abs); err != nil {
		return err
	}

	fmt.Printf("Playing. Press Ctrl+C to stop.\n")
	<-ctx.Done()
	return nil
}

func runStatus(ctx context.Context, args []string) error {
	fs := parseFlags(args, map[string]bool{"json": true})
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	applyFlags(&cfg, fs)
	log := logger(cfg.Log.Level)

	a, err := app.New(app.Options{Config: cfg, Logger: log})
	if err != nil {
		return err
	}
	if err := a.Start(ctx); err != nil {
		return err
	}
	defer a.Shutdown()

	searchCtx, cancel := context.WithTimeout(ctx, discoveryTimeout(fs))
	defer cancel()
	a.Search(searchCtx)

	if fs.bool("json") {
		return printJSON(map[string]any{"devices": a.Devices()})
	}
	for _, d := range a.Devices() {
		fmt.Printf("%-24s %-8s %s\n", d.Name, d.Protocol, d.State)
	}
	return nil
}

func runTransport(ctx context.Context, args []string, action string) error {
	fs := parseFlags(args, map[string]bool{"json": true})
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	applyFlags(&cfg, fs)
	log := logger(cfg.Log.Level)

	a, err := app.New(app.Options{Config: cfg, Logger: log})
	if err != nil {
		return err
	}
	if err := a.Start(ctx); err != nil {
		return err
	}
	defer a.Shutdown()

	searchCtx, cancel := context.WithTimeout(ctx, discoveryTimeout(fs))
	defer cancel()
	a.Search(searchCtx)

	target, err := resolveDevice(a, fs.str("device", ""))
	if err != nil {
		return err
	}

	switch action {
	case "pause":
		err = a.Pause(ctx, target.ID)
	case "play":
		err = a.Resume(ctx, target.ID)
	case "stop":
		err = a.StopPlayback(ctx, target.ID)
	}
	if err != nil {
		return err
	}
	fmt.Printf("%s: ok\n", action)
	return nil
}

func runSeek(ctx context.Context, args []string) error {
	fs := parseFlags(args, map[string]bool{"json": true})
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	applyFlags(&cfg, fs)
	log := logger(cfg.Log.Level)

	position := fs.arg(0)
	if position == "" {
		return fmt.Errorf("seek needs a position, for example 90 or 1:30:00")
	}

	a, err := app.New(app.Options{Config: cfg, Logger: log})
	if err != nil {
		return err
	}
	if err := a.Start(ctx); err != nil {
		return err
	}
	defer a.Shutdown()

	searchCtx, cancel := context.WithTimeout(ctx, discoveryTimeout(fs))
	defer cancel()
	a.Search(searchCtx)

	target, err := resolveDevice(a, fs.str("device", ""))
	if err != nil {
		return err
	}
	if err := a.Seek(ctx, target.ID, position); err != nil {
		return err
	}
	fmt.Printf("seek: ok\n")
	return nil
}

// discoveryTimeout returns how long to wait for devices to appear.
//
// A Samsung TV broadcasts its NOTIFY when it is powered on, so a short wait
// can find nothing. The default is generous enough for that.
func discoveryTimeout(fs *flagSet) time.Duration {
	if v := fs.str("timeout", ""); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 10 * time.Second
}

// pickDevice finds a device by name substring, defaulting to the first.
func pickDevice(devices []app.DeviceInfo, name string) (app.DeviceInfo, bool) {
	if len(devices) == 0 {
		return app.DeviceInfo{}, false
	}
	if name == "" {
		return devices[0], true
	}
	for _, d := range devices {
		if strings.Contains(strings.ToLower(d.Name), strings.ToLower(name)) {
			return d, true
		}
	}
	return app.DeviceInfo{}, false
}

// resolveDevice finds the target device.
//
// Discovery is tried first. When it fails — which happens when another
// instance already holds the discovery socket — a device address given
// explicitly is used instead, so the control commands still work.
func resolveDevice(a *app.App, name string) (app.DeviceInfo, error) {
	if d, ok := a.FindDevice(name); ok {
		return *d, nil
	}
	if url := os.Getenv("STREAMCAST_DEVICE_URL"); url != "" {
		if !a.ConnectToDevice(url) {
			return app.DeviceInfo{}, fmt.Errorf("could not reach the device at %s", url)
		}
		if d, ok := a.FindDevice(name); ok {
			return *d, nil
		}
	}
	return app.DeviceInfo{}, fmt.Errorf("no device found%s", deviceHint(name))
}

// deviceHint explains what to do when no device was found.
func deviceHint(name string) string {
	if name == "" {
		return ""
	}
	return fmt.Sprintf(" matching %q", name)
}

// loadConfig reads the configuration, honouring STREAMCAST_CONFIG.
func loadConfig() (config.Config, error) {
	path := os.Getenv("STREAMCAST_CONFIG")
	if path == "" {
		path = config.DefaultPath()
	}
	return config.Load(path)
}

// applyFlags overlays the command line flags on the configuration.
//
// Every subcommand needs this, not just the server: a flag that is accepted
// but ignored is worse than a flag that is rejected.
func applyFlags(cfg *config.Config, fs *flagSet) {
	if v := fs.str("host", ""); v != "" {
		cfg.Network.Host = v
	}
	if v := fs.str("interface", ""); v != "" {
		cfg.Network.Interface = v
	}
	if v := fs.str("port", ""); v != "" {
		if p, err := strconv.Atoi(v); err == nil {
			cfg.Network.Port = p
		}
	}
	if v := fs.str("log-level", ""); v != "" {
		cfg.Log.Level = v
	}
	if v := fs.str("config", ""); v != "" {
		if c, err := config.Load(v); err == nil {
			*cfg = c
		}
	}
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}

func printVersion() {
	fmt.Printf("castledge 0.1.0 (prototype)\n")
	fmt.Printf("go:        %s\n", runtime.Version())
}

func usage() {
	fmt.Print(`castledge — stream local video to Samsung and LG smart TVs

Usage:
  castledge [command] [flags]

Commands:
  devices              List discovered renderers
  cast <file>          Cast a file to a device
  status               Show device states
  play | pause | stop  Control playback
  seek <position>      Seek to a position (90, 1:30:00, +30)
  doctor               Check the local setup (ffmpeg, firewall, discovery)
  scan <dir>           Scan a media folder and build the library index
  version              Print version information

Flags:
  --config <path>      Configuration file
  --device <name>      Target device (substring match)
  --interface <name>   Network interface
  --host <addr>        Address to advertise in media URLs
  --port <n>           Media server and web UI port
  --timeout <dur>      Discovery timeout (default 5s)
  --json               JSON output
`)
}
