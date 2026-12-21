// Package app wires the pieces together: discovery, the media server, and
// the protocol adapters.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/orlandoburli/castledge/internal/config"
	"github.com/orlandoburli/castledge/internal/discovery/description"
	"github.com/orlandoburli/castledge/internal/discovery/registry"
	"github.com/orlandoburli/castledge/internal/discovery/ssdp"
	"github.com/orlandoburli/castledge/internal/media"
	"github.com/orlandoburli/castledge/internal/protocol/dlna"
)

// Options configures an App.
type Options struct {
	Config config.Config
	Logger *slog.Logger
}

// App is the running application.
type App struct {
	cfg    config.Config
	log    *slog.Logger
	reg    *registry.Registry
	media  *media.Registry
	server *media.Server
	ssdp   *ssdp.Listener

	httpAddr string
	client   *http.Client
	cancel   context.CancelFunc

	// lib is the catalogue. It is nil when no data directory is
	// configured, in which case the library endpoints report an empty
	// catalogue rather than failing.
	lib *libraryState
}

// New creates an app.
func New(opts Options) (*App, error) {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	cfg := opts.Config
	if cfg.Network.Port == 0 {
		cfg.Network.Port = 8080
	}
	return &App{
		cfg:    cfg,
		log:    log,
		reg:    registry.New(),
		media:  media.NewRegistry(),
		client: &http.Client{Timeout: 5 * time.Second},
	}, nil
}

// Start brings up the media server and the discovery listener.
func (a *App) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	a.cancel = cancel

	mux := http.NewServeMux()
	a.server = media.NewServer(a.media, a.log)
	a.server.RegisterHandler(mux)
	a.registerAPI(mux)
	a.registerLibraryAPI(mux)

	addr := fmt.Sprintf(":%d", a.cfg.Network.Port)
	actual, err := media.ListenAndServe(ctx, addr, mux, a.log)
	if err != nil {
		cancel()
		return err
	}
	a.httpAddr = actual
	a.log.Info("media server listening", "address", actual)

	// The catalogue. A failure here is not fatal: the casting features
	// do not depend on it, and the doctor reports the problem.
	if dir := a.dataDir(); dir != "" {
		lib, err := openLibrary(libraryPath(dir))
		if err != nil {
			a.log.Warn("could not open the library", "error", err)
		} else {
			a.lib = lib
			a.log.Info("library opened", "path", libraryPath(dir))
		}
	}

	a.ssdp = ssdp.NewListener(a.log, 30*time.Second, a.cfg.Network.SSDPMX)
	a.ssdp.OnDevice(a.onDevice)
	if err := a.ssdp.Start(ctx); err != nil {
		// A discovery failure is not fatal: the user can still add a
		// device manually, and the media server is already up.
		a.log.Warn("ssdp discovery unavailable", "error", err)
	}
	return nil
}

// Shutdown stops the app's listeners.
func (a *App) Shutdown() {
	if a.cancel != nil {
		a.cancel()
	}
	if a.ssdp != nil {
		a.ssdp.Stop()
	}
	if a.lib != nil {
		_ = a.lib.close()
	}
}

// dataDir returns where the application keeps its data, or "" when none is
// configured.
func (a *App) dataDir() string {
	if a.cfg.Network.DataDir != "" {
		return a.cfg.Network.DataDir
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "Castledge")
}

// Search waits for devices to be discovered.
//
// It returns as soon as at least one device is known, or when the context
// expires. A fixed sleep would be wrong in both directions: too short when a
// Samsung TV takes a moment to broadcast its NOTIFY, and too long when a
// device is already known.
func (a *App) Search(ctx context.Context) {
	if a.DeviceCount() > 0 {
		return
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if a.DeviceCount() > 0 {
				return
			}
		}
	}
}

// RegisterDevice fetches a device description from a URL and registers it.
//
// It is the path used by automatic discovery and, equally, by manual
// entry: a device added by its description URL is registered exactly as one
// found by SSDP.
func (a *App) RegisterDevice(location string) {
	dev, err := description.Fetch(context.Background(), a.client, location)
	if err != nil {
		a.log.Debug("fetch device description", "location", location, "error", err)
		return
	}
	a.registerDevice(dev, location)
}

// onDevice handles a discovered device.
func (a *App) onDevice(msg ssdp.Message) {
	if msg.Location == "" {
		return
	}
	// The search target is NOT used to filter.
	//
	// A Samsung TV's NOTIFY carries NT: upnp:rootdevice and a USN of
	// "uuid:<id>::upnp:rootdevice" — neither mentions MediaRenderer, so
	// filtering on the target would drop every Samsung TV, which is the
	// primary target. Whether a device can render is decided by its
	// description, not by what it advertised.
	dev, err := description.Fetch(context.Background(), a.client, msg.Location)
	if err != nil {
		a.log.Debug("fetch device description", "location", msg.Location, "error", err)
		return
	}
	a.registerDevice(dev, msg.Location)
}

// registerDevice adds a parsed description to the registry.
func (a *App) registerDevice(dev *description.Device, location string) {
	// A device without AVTransport cannot be sent media.
	if !dev.HasService("AVTransport") {
		return
	}

	host, port := splitHostPort(location)
	a.reg.Upsert(&registry.Device{
		ID:           dev.UDN,
		Name:         dev.FriendlyName,
		Manufacturer: dev.Manufacturer,
		Model:        dev.Model,
		Address:      host,
		Port:         port,
		Protocols:    []registry.Protocol{registry.ProtocolDLNA},
		Description:  dev,
		State:        registry.StateIdle,
		LastSeen:     time.Now(),
	})
	a.log.Info("device discovered", "name", dev.FriendlyName, "model", dev.Model, "address", host)
}

// DeviceInfo is the CLI-facing view of a device.
type DeviceInfo struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Manufacturer string   `json:"manufacturer"`
	Model        string   `json:"model"`
	Address      string   `json:"address"`
	Port         int      `json:"port"`
	Protocols    []string `json:"protocols"`
	Protocol     string   `json:"protocol"`
	State        string   `json:"state"`
}

// Devices returns the known devices.
func (a *App) Devices() []DeviceInfo {
	list := a.reg.List()
	out := make([]DeviceInfo, 0, len(list))
	for _, d := range list {
		protocols := make([]string, 0, len(d.Protocols))
		for _, p := range d.Protocols {
			protocols = append(protocols, string(p))
		}
		primary := ""
		if len(protocols) > 0 {
			primary = protocols[0]
		}
		out = append(out, DeviceInfo{
			ID:           d.ID,
			Name:         d.Name,
			Manufacturer: d.Manufacturer,
			Model:        d.Model,
			Address:      d.Address,
			Port:         d.Port,
			Protocols:    protocols,
			Protocol:     primary,
			State:        string(d.State),
		})
	}
	return out
}

// DeviceCount returns the number of known devices.
func (a *App) DeviceCount() int { return a.reg.Len() }

// FindDevice returns a device whose name contains the given text.
//
// The match is case-insensitive and by substring, so "living" finds
// "[TV] Living Room".
func (a *App) FindDevice(name string) (*DeviceInfo, bool) {
	if name == "" {
		list := a.Devices()
		if len(list) == 0 {
			return nil, false
		}
		return &list[0], true
	}
	for _, d := range a.Devices() {
		if strings.Contains(strings.ToLower(d.Name), strings.ToLower(name)) {
			return &d, true
		}
	}
	return nil, false
}

// ConnectToDevice registers a device by its description URL.
//
// This is the manual path: a user who knows the address of their TV can add
// it without relying on discovery working at all. It is also how a control
// command reaches a device when the discovery socket is unavailable.
func (a *App) ConnectToDevice(location string) bool {
	before := a.reg.Len()
	a.RegisterDevice(location)
	return a.reg.Len() > before
}

// MediaBaseURL returns the base URL the TV uses to fetch media.
//
// The host must be one the TV can route to, so a loopback or wildcard
// address is never usable. The port comes from the listener.
func (a *App) MediaBaseURL() string {
	_, port, err := net.SplitHostPort(a.httpAddr)
	if err != nil {
		port = "8080"
	}
	return fmt.Sprintf("http://%s:%s", a.advertisedHost(), port)
}

// WebURL returns the web UI URL.
//
// The UI is bound to loopback by default, so it is reachable from the host
// but not from the network.
func (a *App) WebURL() string {
	_, port, err := net.SplitHostPort(a.httpAddr)
	if err != nil {
		port = "8080"
	}
	return fmt.Sprintf("http://127.0.0.1:%s", port)
}

// advertisedHost returns the address to put in media URLs.
//
// It must be an address the TV can route to, so a loopback or a wildcard
// address is never usable.
func (a *App) advertisedHost() string {
	if a.cfg.Network.Host != "" && a.cfg.Network.Host != "auto" {
		return a.cfg.Network.Host
	}
	// The address of the interface that owns the default route is the
	// one the TV is most likely to reach, because that is the interface
	// the user's own traffic uses.
	if ip := defaultRouteIP(); ip != "" {
		return ip
	}
	return "127.0.0.1"
}

// defaultRouteIP finds the local address used for outbound traffic.
func defaultRouteIP() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return ""
	}
	defer conn.Close()
	addr := conn.LocalAddr().(*net.UDPAddr)
	return addr.IP.String()
}

// Cast plays a file on a device.
//
// When a subtitle file sits next to the media with the same base name, it
// is offered to the device as well.
func (a *App) Cast(ctx context.Context, deviceID, path string) error {
	return a.CastWithSubtitle(ctx, deviceID, path, "")
}

// CastWithSubtitle plays a file, optionally with a named subtitle.
func (a *App) CastWithSubtitle(ctx context.Context, deviceID, path, subtitlePath string) error {
	dev, ok := a.reg.Get(deviceID)
	if !ok {
		return fmt.Errorf("unknown device %s", deviceID)
	}
	if dev.Description == nil {
		return fmt.Errorf("device %s has no UPnP description", dev.Name)
	}

	av, hasAV := dev.Description.FindService("AVTransport")
	if !hasAV {
		return fmt.Errorf("device %s does not expose AVTransport", dev.Name)
	}
	rc, _ := dev.Description.FindService("RenderingControl")
	cm, _ := dev.Description.FindService("ConnectionManager")

	client := dlna.NewClient(
		resolveURL(dev.Description.Location, av.ControlURL),
		resolveURL(dev.Description.Location, rc.ControlURL),
		resolveURL(dev.Description.Location, cm.ControlURL),
		resolveURL(dev.Description.Location, av.EventSubURL),
	)

	// Register the file and get a URL the TV can fetch.
	session, err := a.media.Create()
	if err != nil {
		return err
	}
	src, err := media.NewFileSource(path)
	if err != nil {
		return err
	}
	headers := map[string]string{
		"contentFeatures.dlna.org": dlna.DefaultProtocolInfo(src.Type, true),
	}
	resourceID, err := session.Register(src, headers)
	if err != nil {
		return err
	}
	mediaURL := fmt.Sprintf("%s/m/%s/%s", a.MediaBaseURL(), session.Token, resourceID)

	// A sidecar subtitle, if one was given or can be found next to the
	// media.
	subPath := subtitlePath
	if subPath == "" {
		subPath = findSidecar(path)
	}

	var subtitleURL string
	if subPath != "" {
		subSrc, err := media.NewSubtitleSource(subPath)
		if err != nil {
			a.log.Warn("subtitle", "path", subPath, "error", err)
		} else {
			// Samsung's extension is included alongside the standard
			// one, because different firmware generations honour
			// different elements.
			headers := map[string]string{
				"CaptionInfo.sec": "ServiceName=Samsung;ServiceType=Sec;Name=" + subSrc.Format + ";Type=Subtitle",
			}
			subID, err := session.Register(subSrc, headers)
			if err != nil {
				a.log.Warn("register subtitle", "error", err)
			} else {
				subtitleURL = fmt.Sprintf("%s/m/%s/%s", a.MediaBaseURL(), session.Token, subID)
			}
		}
	}

	didl := dlna.BuildDIDL(dlna.DIDLOptions{
		Title:               baseName(path),
		URI:                 mediaURL,
		ContentType:         src.Type,
		SizeBytes:           src.Size,
		SubtitleURI:         subtitleURL,
		SubtitleContentType: "text/srt",
		Samsung:             subtitleURL != "",
	})

	result, err := client.Cast(ctx, dlna.CastRequest{
		URI:  mediaURL,
		DIDL: didl,
	}, dlna.WithLogger(a.log))
	if err != nil {
		a.media.Remove(session.Token)
		return err
	}
	a.reg.SetState(deviceID, registry.StatePlaying)
	a.log.Info("cast started", "device", dev.Name, "state", result.State, "attempts", result.Attempts)
	return nil
}

// Pause pauses playback on a device.
func (a *App) Pause(ctx context.Context, deviceID string) error {
	client, err := a.clientFor(deviceID)
	if err != nil {
		return err
	}
	if err := client.Pause(ctx); err != nil {
		return err
	}
	a.reg.SetState(deviceID, registry.StatePaused)
	return nil
}

// Resume resumes playback on a device.
func (a *App) Resume(ctx context.Context, deviceID string) error {
	client, err := a.clientFor(deviceID)
	if err != nil {
		return err
	}
	if err := client.Play(ctx); err != nil {
		return err
	}
	a.reg.SetState(deviceID, registry.StatePlaying)
	return nil
}

// StopPlayback stops playback on a device.
func (a *App) StopPlayback(ctx context.Context, deviceID string) error {
	client, err := a.clientFor(deviceID)
	if err != nil {
		return err
	}
	if err := client.Stop(ctx); err != nil {
		return err
	}
	a.reg.SetState(deviceID, registry.StateIdle)
	return nil
}

// Seek moves playback to a position.
//
// The position accepts seconds ("90"), a clock time ("1:30:00"), or a
// relative offset ("+30", "-10").
func (a *App) Seek(ctx context.Context, deviceID, position string) error {
	client, err := a.clientFor(deviceID)
	if err != nil {
		return err
	}

	target, err := parsePosition(position)
	if err != nil {
		return err
	}

	unit := "REL_TIME"
	if !strings.HasPrefix(position, "+") && !strings.HasPrefix(position, "-") {
		// An absolute time is only meaningful relative to the current
		// position, which the renderer does not expose reliably.
		unit = "REL_TIME"
	}
	// A renderer that is still loading answers a seek with 701, so the
	// seek is retried briefly rather than reported as a failure.
	if err := client.SeekWithRetry(ctx, unit, target, 5*time.Second); err != nil {
		return err
	}
	return nil
}

// clientFor builds a DLNA client for a device.
func (a *App) clientFor(deviceID string) (*dlna.Client, error) {
	dev, ok := a.reg.Get(deviceID)
	if !ok {
		return nil, fmt.Errorf("unknown device %s", deviceID)
	}
	if dev.Description == nil {
		return nil, fmt.Errorf("device %s has no UPnP description", dev.Name)
	}
	av, hasAV := dev.Description.FindService("AVTransport")
	if !hasAV {
		return nil, fmt.Errorf("device %s does not expose AVTransport", dev.Name)
	}
	rc, _ := dev.Description.FindService("RenderingControl")
	cm, _ := dev.Description.FindService("ConnectionManager")

	return dlna.NewClient(
		resolveURL(dev.Description.Location, av.ControlURL),
		resolveURL(dev.Description.Location, rc.ControlURL),
		resolveURL(dev.Description.Location, cm.ControlURL),
		resolveURL(dev.Description.Location, av.EventSubURL),
	), nil
}

// parsePosition converts a seek argument to the UPnP time format.
func parsePosition(position string) (string, error) {
	p := strings.TrimSpace(position)
	if p == "" {
		return "", fmt.Errorf("empty position")
	}

	relative := false
	if strings.HasPrefix(p, "+") || strings.HasPrefix(p, "-") {
		relative = true
	}

	neg := strings.HasPrefix(p, "-")
	digits := strings.TrimLeft(p, "+-")

	var seconds int
	if strings.Contains(digits, ":") {
		parts := strings.Split(digits, ":")
		if len(parts) > 3 {
			return "", fmt.Errorf("invalid time %q", position)
		}
		for _, part := range parts {
			n, err := strconv.Atoi(part)
			if err != nil {
				return "", fmt.Errorf("invalid time %q", position)
			}
			seconds = seconds*60 + n
		}
	} else {
		n, err := strconv.Atoi(digits)
		if err != nil {
			return "", fmt.Errorf("invalid position %q", position)
		}
		seconds = n
	}

	if relative {
		sign := "+"
		if neg {
			sign = "-"
		}
		return fmt.Sprintf("%s%d:%02d:%02d", sign, seconds/3600, (seconds%3600)/60, seconds%60), nil
	}
	return fmt.Sprintf("%d:%02d:%02d", seconds/3600, (seconds%3600)/60, seconds%60), nil
}

// resolveURL resolves a possibly-relative control URL against a base.
func resolveURL(base, ref string) string {
	if ref == "" {
		return ""
	}
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		return ref
	}
	baseURL, err := parseURL(base)
	if err != nil {
		return ref
	}
	refURL, err := parseURL(ref)
	if err != nil {
		return ref
	}
	return baseURL.ResolveReference(refURL).String()
}

// splitHostPort splits a URL into its host and port.
func splitHostPort(location string) (string, int) {
	u, err := parseURL(location)
	if err != nil {
		return "", 0
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		port = 80
	}
	return u.Hostname(), port
}

// parseURL parses a URL.
func parseURL(raw string) (*url.URL, error) {
	return url.Parse(raw)
}

// sidecarExtensions are the subtitle formats looked for next to a media
// file.
var sidecarExtensions = []string{".srt", ".ass", ".ssa", ".vtt", ".sub", ".idx"}

// findSidecar looks for a subtitle file next to the media.
//
// The match is on the base name with the extension replaced, which is the
// convention every player uses. A language-tagged file such as
// "film.en.srt" is preferred over a plain "film.srt".
func findSidecar(mediaPath string) string {
	base := strings.TrimSuffix(mediaPath, filepath.Ext(mediaPath))

	// Prefer a language-tagged file.
	for _, ext := range sidecarExtensions {
		matches, err := filepath.Glob(base + ".*" + ext)
		if err != nil || len(matches) == 0 {
			continue
		}
		sort.Strings(matches)
		return matches[0]
	}

	// Then an exact match.
	for _, ext := range sidecarExtensions {
		candidate := base + ext
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate
		}
	}
	return ""
}

// baseName returns the file name without its directory.
func baseName(path string) string {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		return path[i+1:]
	}
	return path
}
