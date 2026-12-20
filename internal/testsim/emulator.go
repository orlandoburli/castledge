// Package testsim provides a fake Samsung TV that speaks real DLNA/UPnP AV
// over real HTTP and SSDP on localhost.
//
// It exists so the StreamCast sender can be exercised end-to-end without
// hardware, including the Samsung behaviours that break real casts:
//
//   - a HEAD probe before playback, refused when Content-Length is missing,
//     zero, or the response is chunked (docs/DEVICE-COMPATIBILITY.md §2.4);
//   - the allow-connection prompt, which gates playback and makes the
//     renderer discard Play (docs/PROTOCOLS.md §2.10);
//   - the permanent 705 transport lock, cleared only by Stop
//     (docs/PROTOCOLS.md §2.7.1);
//   - the SEC_ User-Agent requirement on subtitle requests
//     (docs/SUBTITLES.md §3.4);
//   - SSDP that ignores M-SEARCH and only broadcasts NOTIFY
//     (docs/PROTOCOLS.md §2.1.1).
//
// The emulator binds real sockets and performs real HTTP fetches of the media
// URL, so the sender's Range implementation is exercised by an actual client.
// Everything it asked for is recorded and can be asserted on.
//
// This is a test fixture, not a product feature.
package testsim

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Transport states, as reported by GetTransportInfo.
const (
	StateNoMediaPresent = "NO_MEDIA_PRESENT"
	StateStopped        = "STOPPED"
	StatePlaying        = "PLAYING"
	StatePaused         = "PAUSED"
	StateTransitioning  = "TRANSITIONING"
)

// Config configures the emulator.
//
// The boolean fields cannot be distinguished from "unset" in Go, so New
// honours exactly what is passed. Start from DefaultConfig and override what
// a test needs; a bare Config{} disables the HEAD probe, the SEC_ gate and
// auto-approval.
type Config struct {
	// FriendlyName is the <friendlyName> in the device description.
	FriendlyName string

	// ModelName is the <modelName> and <modelNumber>.
	ModelName string

	// Address is the HTTP listen address, e.g. "127.0.0.1:0". Port 0 picks a
	// free port; use Address() to read the real one.
	Address string

	// DescriptionPath is the device description path.
	DescriptionPath string

	// ControlPath is the AVTransport SOAP control path. The RenderingControl
	// and ConnectionManager paths are derived from it.
	ControlPath string

	// AutoApprove skips the allow-connection prompt: with it set, the first
	// SetAVTransportURI does not leave the transport waiting for approval.
	AutoApprove bool

	// IgnoreMSearch makes the emulator ignore SSDP M-SEARCH entirely and rely
	// on NOTIFY, which is what a real Samsung TV does.
	IgnoreMSearch bool

	// RequireSECUserAgent gates the emulator's own subtitle endpoint on a
	// User-Agent containing "SEC_".
	RequireSECUserAgent bool

	// EnforceHEADProbe makes the emulator probe the media URL with HEAD after
	// SetAVTransportURI and refuse to play when the probe is unusable.
	EnforceHEADProbe bool

	// Logger receives diagnostics. Defaults to slog.Default().
	Logger *slog.Logger

	// UDN is the device identity. Defaults to a random uuid.
	UDN string

	// SSDPAddress is the SSDP bind address. The default, "0.0.0.0:1900",
	// receives both multicast and unicast discovery traffic — a wildcard bind
	// is required for multicast delivery, and a unicast M-SEARCH sent to
	// 127.0.0.1:1900 still arrives. Bind "127.0.0.1:1900" to keep the socket
	// off the LAN, at the cost of missing multicast M-SEARCH.
	//
	// Caveat on Linux: with SO_REUSEPORT the kernel hands a *unicast*
	// datagram for 127.0.0.1:1900 to exactly one of the sockets sharing the
	// port, so a co-located sender may not see a unicast M-SEARCH reply.
	// Multicast is delivered to every socket that joined the group, which is
	// the path the sender is expected to use.
	SSDPAddress string

	// SSDPTarget is where NOTIFY advertisements are sent. Defaults to the
	// SSDP multicast group.
	SSDPTarget string

	// SSDPOptional lets Start succeed when the SSDP socket cannot be bound —
	// for example because another process already holds UDP 1900. The failure
	// is recorded in Warnings() instead.
	SSDPOptional bool

	// LoopbackUnicastNotify also sends a unicast copy of each multicast NOTIFY
	// to 127.0.0.1:1900, so a sender that bound loopback without joining the
	// group still discovers the device.
	LoopbackUnicastNotify bool

	// NotifyInterval is the ssdp:alive period.
	NotifyInterval time.Duration

	// TrackDuration is the fallback track duration used when the DIDL
	// metadata carries none. Empty means unknown.
	TrackDuration string

	// SeekBytesPerSecond converts a seek target into a byte offset when the
	// track duration or size is unknown.
	SeekBytesPerSecond int64

	// MaxFetchBytes caps how much of the media body the emulator reads.
	MaxFetchBytes int64

	// FetchTimeout bounds a media or subtitle GET.
	FetchTimeout time.Duration

	// ProbeTimeout bounds the HEAD probe.
	ProbeTimeout time.Duration
}

// DefaultConfig returns the documented defaults: a Samsung QN90B named
// "[TV] Living Room", auto-approving, enforcing the HEAD probe and the SEC_
// subtitle gate, and answering M-SEARCH.
func DefaultConfig() Config {
	return Config{
		FriendlyName:          "[TV] Living Room",
		ModelName:             "QN90B",
		Address:               "127.0.0.1:0",
		DescriptionPath:       "/dmr/description.xml",
		ControlPath:           "/dmr/AVTransport/control",
		AutoApprove:           true,
		IgnoreMSearch:         false,
		RequireSECUserAgent:   true,
		EnforceHEADProbe:      true,
		SSDPAddress:           "0.0.0.0:1900",
		SSDPTarget:            ssdpDefaultTarget,
		LoopbackUnicastNotify: true,
		NotifyInterval:        30 * time.Second,
		SeekBytesPerSecond:    1 << 20,
		MaxFetchBytes:         1 << 20,
		FetchTimeout:          30 * time.Second,
		ProbeTimeout:          5 * time.Second,
	}
}

// Emulator is a fake Samsung TV. It is safe for concurrent use.
type Emulator struct {
	cfg    Config
	log    *slog.Logger
	client *http.Client

	mu                 sync.Mutex
	state              string
	waiting            bool
	denied             bool
	uri                string
	meta               didlMetadata
	probe              *HeadProbe
	playRefusal        string
	trackDuration      time.Duration
	posBase            time.Duration
	posSince           time.Time
	requests           []MediaRequest
	pendingSubtitles   []string
	subtitlePaths      map[string]struct{}
	fetchCancel        context.CancelFunc
	ignoredMSearches   int
	notifyCount        int
	warnings           []string
	started            bool
	stopped            bool
	addr               string
	advertisedHostPort string
	ssdpAddr           string

	// ssdpConn and ssdpTarget are written once during Start and read
	// afterwards; ssdpSendMu serialises sends because setting the multicast
	// interface mutates socket state.
	ssdpConn   *net.UDPConn
	ssdpTarget *net.UDPAddr
	ssdpSendMu sync.Mutex

	httpSrv  *http.Server
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	stopOnce sync.Once
	stopErr  error
	stopCh   chan struct{}
}

// New builds an emulator. It does not bind anything; call Start.
//
// String and duration fields left empty fall back to DefaultConfig. Boolean
// fields are honoured as given — see the Config doc comment.
func New(cfg Config) (*Emulator, error) {
	def := DefaultConfig()

	if cfg.FriendlyName == "" {
		cfg.FriendlyName = def.FriendlyName
	}
	if cfg.ModelName == "" {
		cfg.ModelName = def.ModelName
	}
	if cfg.Address == "" {
		cfg.Address = def.Address
	}
	if cfg.DescriptionPath == "" {
		cfg.DescriptionPath = def.DescriptionPath
	}
	if cfg.ControlPath == "" {
		cfg.ControlPath = def.ControlPath
	}
	if cfg.SSDPAddress == "" {
		cfg.SSDPAddress = def.SSDPAddress
	}
	if cfg.SSDPTarget == "" {
		cfg.SSDPTarget = def.SSDPTarget
	}
	if cfg.NotifyInterval <= 0 {
		cfg.NotifyInterval = def.NotifyInterval
	}
	if cfg.SeekBytesPerSecond <= 0 {
		cfg.SeekBytesPerSecond = def.SeekBytesPerSecond
	}
	if cfg.MaxFetchBytes <= 0 {
		cfg.MaxFetchBytes = def.MaxFetchBytes
	}
	if cfg.FetchTimeout <= 0 {
		cfg.FetchTimeout = def.FetchTimeout
	}
	if cfg.ProbeTimeout <= 0 {
		cfg.ProbeTimeout = def.ProbeTimeout
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	if !strings.HasPrefix(cfg.DescriptionPath, "/") {
		return nil, fmt.Errorf("testsim: DescriptionPath %q must start with /", cfg.DescriptionPath)
	}
	if !strings.HasPrefix(cfg.ControlPath, "/") {
		return nil, fmt.Errorf("testsim: ControlPath %q must start with /", cfg.ControlPath)
	}

	if cfg.UDN == "" {
		udn, err := newUDN()
		if err != nil {
			return nil, err
		}
		cfg.UDN = udn
	} else if !strings.HasPrefix(cfg.UDN, "uuid:") {
		cfg.UDN = "uuid:" + cfg.UDN
	}

	target, err := net.ResolveUDPAddr("udp4", cfg.SSDPTarget)
	if err != nil {
		return nil, fmt.Errorf("testsim: resolve SSDPTarget %q: %w", cfg.SSDPTarget, err)
	}

	return &Emulator{
		cfg:           cfg,
		log:           cfg.Logger,
		state:         StateNoMediaPresent,
		subtitlePaths: make(map[string]struct{}),
		ssdpTarget:    target,
		stopCh:        make(chan struct{}),
		client: &http.Client{
			Timeout: cfg.FetchTimeout,
			Transport: &http.Transport{
				// Compression would let the transport rewrite Content-Length,
				// which is exactly what the HEAD probe is judging.
				DisableCompression: true,
				MaxIdleConns:       4,
			},
		},
	}, nil
}

// newUDN returns a random RFC 4122 version 4 UDN.
func newUDN() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("testsim: generate UDN: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("uuid:%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// Start binds the HTTP and SSDP listeners and returns once both are up.
//
// The emulator runs until Stop is called or ctx is cancelled; Start itself
// does not block.
func (e *Emulator) Start(ctx context.Context) error {
	e.mu.Lock()
	if e.started {
		e.mu.Unlock()
		return errors.New("testsim: emulator already started")
	}
	if e.stopped {
		e.mu.Unlock()
		return errors.New("testsim: emulator already stopped")
	}
	e.started = true
	e.mu.Unlock()

	runCtx, cancel := context.WithCancel(ctx)
	e.mu.Lock()
	e.ctx = runCtx
	e.cancel = cancel
	e.mu.Unlock()

	ln, err := net.Listen("tcp", e.cfg.Address)
	if err != nil {
		e.abortStart()
		return fmt.Errorf("testsim: listen on %s: %w", e.cfg.Address, err)
	}

	e.mu.Lock()
	e.addr = ln.Addr().String()
	e.advertisedHostPort = advertisedHostPort(ln.Addr())
	e.mu.Unlock()

	srv := &http.Server{
		Handler:           e.handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	e.mu.Lock()
	e.httpSrv = srv
	e.mu.Unlock()

	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			e.log.Error("testsim: HTTP server stopped", "error", err)
		}
	}()

	if err := e.startSSDP(); err != nil {
		if !e.cfg.SSDPOptional {
			e.abortStart()
			_ = srv.Close()
			return fmt.Errorf("testsim: start SSDP: %w", err)
		}
		e.addWarning("ssdp: disabled: " + err.Error())
	}

	// Cancelling the caller's context stops the emulator, so a test can scope
	// it with t.Context() or a cancel func.
	go func() {
		select {
		case <-ctx.Done():
			_ = e.Stop()
		case <-e.stopCh:
		}
	}()

	e.log.Info("testsim: emulator started",
		"description", e.DescriptionURL(),
		"ssdp", e.SSDPAddress())

	return nil
}

// abortStart resets the started flag so a failed Start can be retried.
func (e *Emulator) abortStart() {
	if e.cancel != nil {
		e.cancel()
	}
	e.mu.Lock()
	e.started = false
	e.mu.Unlock()
}

// Stop shuts the emulator down. It is safe to call more than once.
func (e *Emulator) Stop() error {
	e.stopOnce.Do(func() {
		e.mu.Lock()
		e.stopped = true
		conn := e.ssdpConn
		srv := e.httpSrv
		cancel := e.cancel
		e.mu.Unlock()

		// Announce departure before closing the socket: a TV sends ssdp:byebye
		// when it powers off, and a sender should honour it
		// (docs/PROTOCOLS.md §2.1).
		if conn != nil {
			if err := e.sendNotify(ntsByeBye); err != nil {
				e.addWarning("ssdp: byebye NOTIFY failed: " + err.Error())
			}
		}

		if cancel != nil {
			cancel()
		}
		close(e.stopCh)

		if conn != nil {
			_ = conn.Close()
		}
		if srv != nil {
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer shutdownCancel()
			if err := srv.Shutdown(shutdownCtx); err != nil {
				_ = srv.Close()
			}
		}

		e.waitForGoroutines()
	})

	return e.stopErr
}

// waitForGoroutines waits for the read, advertise and fetch goroutines, but
// never hangs a test on one that will not come back.
func (e *Emulator) waitForGoroutines() {
	done := make(chan struct{})
	go func() {
		e.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		e.log.Warn("testsim: goroutines did not stop in time")
	}
}

// isStopped reports whether Stop has run.
func (e *Emulator) isStopped() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stopped
}

// handler builds the emulator's HTTP routes.
func (e *Emulator) handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc(e.cfg.DescriptionPath, e.handleDescription)
	for _, svc := range serviceDefs {
		mux.HandleFunc(e.serviceControlPath(svc.Name), e.handleSOAP)
		mux.HandleFunc(e.serviceEventPath(svc.Name), e.handleEvent)
	}

	mux.HandleFunc("/control/approve", e.handleApprove)
	mux.HandleFunc("/control/deny", e.handleDeny)
	mux.HandleFunc("/control/reset", e.handleReset)
	mux.HandleFunc("/control/notify", e.handleNotify)
	mux.HandleFunc("/control/state", e.handleState)

	// Anything else is a subtitle resource or a 404.
	mux.HandleFunc("/", e.handleFallback)

	return mux
}

// handleSOAP serves AVTransport, RenderingControl and ConnectionManager
// control requests.
func (e *Emulator) handleSOAP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSOAPBody))
	if err != nil {
		// A body over the cap, or a truncated read, is the sender's problem.
		writeSOAPFault(w, errCodeInvalidArgs, "Invalid Args")
		return
	}

	req, err := parseSOAPRequest(r.Header.Get("SOAPAction"), body)
	if err != nil {
		writeSOAPFault(w, errCodeInvalidAction, "Invalid Action")
		return
	}

	args, upnpErr := e.dispatch(req)
	if upnpErr != nil {
		writeSOAPFault(w, upnpErr.Code, upnpErr.Description)
		return
	}
	writeSOAPResponse(w, req.ServiceType, req.Action+"Response", args)
}

// handleEvent accepts GENA subscriptions.
//
// Subscriptions are acknowledged but no LastChange notifications are
// delivered: polling GetTransportInfo is the supported path, which matches
// how UPnP AV treats GENA as optional (docs/PROTOCOLS.md §2.9).
func (e *Emulator) handleEvent(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "SUBSCRIBE":
		w.Header().Set("SID", "uuid:"+strings.TrimPrefix(e.cfg.UDN, "uuid:")+"-sub")
		w.Header().Set("TIMEOUT", "Second-300")
		w.Header().Set("Server", samsungServerHeader)
		w.WriteHeader(http.StatusOK)
	case "UNSUBSCRIBE":
		w.Header().Set("Server", samsungServerHeader)
		w.WriteHeader(http.StatusOK)
	default:
		w.Header().Set("Allow", "SUBSCRIBE, UNSUBSCRIBE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleApprove answers the on-screen allow-connection prompt.
func (e *Emulator) handleApprove(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}

	e.mu.Lock()
	e.waiting = false
	e.denied = false
	e.mu.Unlock()

	e.log.Info("testsim: connection approved")
	e.writeStatus(w, http.StatusOK)
}

// handleDeny answers the on-screen prompt with "no".
//
// Samsung remembers a denial: no further prompt appears and playback simply
// never starts, until the device is cleared (docs/PROTOCOLS.md §2.10). The
// emulator keeps the denial until /control/approve or /control/reset.
func (e *Emulator) handleDeny(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}

	e.mu.Lock()
	e.waiting = false
	e.denied = true
	e.cancelFetchLocked()
	e.mu.Unlock()

	e.log.Info("testsim: connection denied")
	e.writeStatus(w, http.StatusOK)
}

// handleReset returns the transport to its power-on state.
func (e *Emulator) handleReset(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}

	e.mu.Lock()
	e.cancelFetchLocked()
	e.waiting = false
	e.denied = false
	e.uri = ""
	e.meta = didlMetadata{}
	e.probe = nil
	e.playRefusal = ""
	e.trackDuration = 0
	e.posBase = 0
	e.posSince = time.Time{}
	e.pendingSubtitles = nil
	e.state = StateNoMediaPresent
	e.mu.Unlock()

	e.writeStatus(w, http.StatusOK)
}

// handleNotify triggers an immediate ssdp:alive broadcast.
func (e *Emulator) handleNotify(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	if err := e.SendNotify(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	e.writeStatus(w, http.StatusOK)
}

// handleState reports the emulator's current state as JSON, which is handy
// when debugging a sender test.
func (e *Emulator) handleState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	e.writeStatus(w, http.StatusOK)
}

// requirePost rejects anything but POST and reports whether the caller may
// continue.
func requirePost(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodPost {
		return true
	}
	w.Header().Set("Allow", http.MethodPost)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

// emulatorStatus is the JSON body of /control/state.
type emulatorStatus struct {
	State            string   `json:"state"`
	Waiting          bool     `json:"waiting"`
	Denied           bool     `json:"denied"`
	CurrentURI       string   `json:"currentURI"`
	PlayRefusal      string   `json:"playRefusal"`
	RequestedRanges  []string `json:"requestedRanges"`
	IgnoredMSearches int      `json:"ignoredMSearches"`
	NotifyCount      int      `json:"notifyCount"`
	Warnings         []string `json:"warnings"`
}

// writeStatus writes the current status as JSON.
func (e *Emulator) writeStatus(w http.ResponseWriter, status int) {
	e.mu.Lock()
	payload := emulatorStatus{
		State:            e.state,
		Waiting:          e.waiting,
		Denied:           e.denied,
		CurrentURI:       e.uri,
		PlayRefusal:      e.playRefusal,
		RequestedRanges:  e.rangesLocked(),
		IgnoredMSearches: e.ignoredMSearches,
		NotifyCount:      e.notifyCount,
		Warnings:         append([]string(nil), e.warnings...),
	}
	e.mu.Unlock()

	body, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// DescriptionURL returns the absolute URL of the device description, or ""
// before Start.
func (e *Emulator) DescriptionURL() string {
	e.mu.Lock()
	host := e.advertisedHostPort
	e.mu.Unlock()
	if host == "" {
		return ""
	}
	return "http://" + host + e.cfg.DescriptionPath
}

// Address returns the bound HTTP host:port, or "" before Start.
func (e *Emulator) Address() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.addr
}

// SSDPAddress returns the bound SSDP address, or "" before Start or when SSDP
// is disabled.
func (e *Emulator) SSDPAddress() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ssdpAddr
}

// UDN returns the device identity, without the "uuid:" prefix stripped.
func (e *Emulator) UDN() string { return e.cfg.UDN }

// FriendlyName returns the advertised friendly name.
func (e *Emulator) FriendlyName() string { return e.cfg.FriendlyName }

// State returns the transport state as GetTransportInfo reports it. While the
// approval prompt is pending this is STOPPED; use WaitingForApproval to tell
// the two apart.
func (e *Emulator) State() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

// WaitingForApproval reports whether the allow-connection prompt is pending.
func (e *Emulator) WaitingForApproval() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.waiting
}

// Denied reports whether the connection was denied on the TV.
func (e *Emulator) Denied() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.denied
}

// CurrentURI returns the media URL from the last successful
// SetAVTransportURI.
func (e *Emulator) CurrentURI() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.uri
}

// LastPlayRefusal explains why the last Play did not start playback, or "" if
// it did.
func (e *Emulator) LastPlayRefusal() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.playRefusal
}

// LastHeadProbe returns the most recent HEAD probe result.
func (e *Emulator) LastHeadProbe() (HeadProbe, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.probe == nil {
		return HeadProbe{}, false
	}
	return *e.probe, true
}

// RequestedRanges returns the Range header of every GET the emulator issued
// against a media or subtitle URL, in order.
//
// An empty string means that request carried no Range header, i.e. it asked
// for the whole entity. HEAD probes are not included; use MediaRequests for
// the full transcript.
func (e *Emulator) RequestedRanges() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.rangesLocked()
}

// rangesLocked is RequestedRanges for callers that already hold e.mu.
func (e *Emulator) rangesLocked() []string {
	out := make([]string, 0, len(e.requests))
	for _, req := range e.requests {
		if req.Method != http.MethodGet {
			continue
		}
		out = append(out, req.Range)
	}
	return out
}

// MediaRequests returns a copy of every HTTP request the emulator made
// against a media or subtitle URL, including HEAD probes.
func (e *Emulator) MediaRequests() []MediaRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]MediaRequest(nil), e.requests...)
}

// IgnoredMSearches counts the M-SEARCH datagrams dropped in Samsung mode.
func (e *Emulator) IgnoredMSearches() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ignoredMSearches
}

// NotifyCount counts the NOTIFY advertisements sent.
func (e *Emulator) NotifyCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.notifyCount
}

// Warnings returns the setup problems recorded so far — failed multicast
// joins, undeliverable NOTIFYs and the like. A silent discovery failure is
// the classic "it just doesn't work" bug, so nothing is swallowed.
func (e *Emulator) Warnings() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.warnings...)
}

// SetState forces the transport state.
//
// This models the TV's own remote: the user stops playback, the player
// closes, and the renderer keeps reporting PLAYING — leaving the transport
// locked so every later SetAVTransportURI fails with 705 until a Stop
// (docs/PROTOCOLS.md §2.7.1). Unknown values are ignored.
func (e *Emulator) SetState(state string) {
	switch state {
	case StateNoMediaPresent, StateStopped, StatePlaying, StatePaused, StateTransitioning:
	default:
		e.log.Warn("testsim: ignoring unknown transport state", "state", state)
		return
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	e.waiting = false
	e.setStateLocked(state)
}

// SendNotify broadcasts ssdp:alive immediately.
func (e *Emulator) SendNotify() error {
	if err := e.sendNotify(ntsAlive); err != nil {
		return fmt.Errorf("testsim: send NOTIFY: %w", err)
	}
	return nil
}

// addWarning records a setup or delivery problem.
func (e *Emulator) addWarning(msg string) {
	e.mu.Lock()
	e.warnings = append(e.warnings, msg)
	e.mu.Unlock()
	e.log.Warn("testsim: " + msg)
}

// samsungUserAgent is the User-Agent a Samsung renderer sends. It contains
// "SEC_", which some firmware requires on subtitle requests
// (docs/DEVICE-COMPATIBILITY.md §2.4).
func samsungUserAgent(friendlyName string) string {
	return fmt.Sprintf("SEC_HHP_%s/1.0 UPnP/1.0", friendlyName)
}

// advertisedHostPort turns a listener address into something a peer can
// actually dial: a wildcard bind is advertised as loopback, because a
// localhost fixture is the normal case.
func advertisedHostPort(addr net.Addr) string {
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsUnspecified() {
		return net.JoinHostPort("127.0.0.1", port)
	}
	return net.JoinHostPort(host, port)
}
