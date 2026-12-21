package app

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Check is one diagnostic result.
type Check struct {
	// Name is what was checked.
	Name string

	// Status is "ok", "warn" or "fail".
	Status string

	// Detail explains the result.
	Detail string

	// Fix is a command that resolves the problem, when there is one.
	Fix string
}

// DoctorReport is the result of a preflight.
type DoctorReport struct {
	Checks []Check
}

// OK reports whether every check passed or only warned.
func (r *DoctorReport) OK() bool {
	for _, c := range r.Checks {
		if c.Status == "fail" {
			return false
		}
	}
	return true
}

// Failures returns the number of failing checks.
func (r *DoctorReport) Failures() int {
	n := 0
	for _, c := range r.Checks {
		if c.Status == "fail" {
			n++
		}
	}
	return n
}

// Warnings returns the number of warnings.
func (r *DoctorReport) Warnings() int {
	n := 0
	for _, c := range r.Checks {
		if c.Status == "warn" {
			n++
		}
	}
	return n
}

// Doctor runs the preflight checks.
//
// It exists because the most common failure on Windows is silent: the
// firewall blocks the TV's request for the file, and the app reports
// nothing. Every check here corresponds to a way the cast can fail for a
// reason the user cannot otherwise see.
func (a *App) Doctor(ctx context.Context) *DoctorReport {
	report := &DoctorReport{}

	report.Checks = append(report.Checks, a.checkFFmpeg())
	report.Checks = append(report.Checks, a.checkEncoders())
	report.Checks = append(report.Checks, a.checkNetworkProfile())
	report.Checks = append(report.Checks, a.checkSSDPService())
	report.Checks = append(report.Checks, a.checkFirewall())
	report.Checks = append(report.Checks, a.checkReachability())
	return report
}

// checkFFmpeg verifies ffmpeg and ffprobe are present and runnable.
func (a *App) checkFFmpeg() Check {
	c := Check{Name: "ffmpeg", Status: "ok"}

	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		c.Status = "fail"
		c.Detail = "ffmpeg was not found on PATH"
		c.Fix = "Install it and add it to PATH. On Windows: winget install Gyan.FFmpeg"
		return c
	}
	c.Detail = "found at " + ffmpeg

	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		// Without ffprobe there is no capability detection and no
		// metadata, so the file still plays but the plan cannot be
		// computed.
		c.Status = "warn"
		c.Detail = "ffmpeg found, but ffprobe was not found"
		c.Fix = "Install the full ffmpeg package, which includes ffprobe"
		return c
	}

	out, err := exec.CommandContext(context.Background(), ffmpeg, "-version").Output()
	if err == nil {
		version := "unknown"
		if line, _, ok := strings.Cut(string(out), "\n"); ok {
			version = strings.TrimSpace(strings.TrimPrefix(line, "ffmpeg version "))
		}
		c.Detail = "ffmpeg " + version + " (" + probe + ")"
	}
	return c
}

// checkEncoders lists the available hardware encoders.
func (a *App) checkEncoders() Check {
	c := Check{Name: "Hardware encoders", Status: "ok"}

	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		c.Status = "warn"
		c.Detail = "cannot check without ffmpeg"
		return c
	}

	out, err := exec.CommandContext(context.Background(), ffmpeg, "-hide_banner", "-encoders").Output()
	if err != nil {
		c.Status = "warn"
		c.Detail = "could not list the encoders"
		return c
	}

	var found []string
	for _, name := range []string{"h264_nvenc", "hevc_nvenc", "h264_qsv", "hevc_qsv", "h264_amf", "hevc_amf", "h264_videotoolbox", "hevc_videotoolbox", "h264_vaapi"} {
		if strings.Contains(string(out), name) {
			found = append(found, strings.TrimPrefix(name, "h264_"))
		}
	}
	if len(found) == 0 {
		c.Status = "warn"
		c.Detail = "no hardware encoders found; software encoding (libx264) will be used"
		c.Fix = "Install a full ffmpeg build: the 'essentials' builds omit hardware encoders"
		return c
	}
	c.Detail = "available: " + strings.Join(found, ", ")
	return c
}

// checkNetworkProfile reports the Windows network profile.
//
// The profile decides which firewall rules apply. On "Public" the media
// server is blocked, and the failure is silent.
func (a *App) checkNetworkProfile() Check {
	c := Check{Name: "Network profile", Status: "ok"}

	if runtime.GOOS != "windows" {
		c.Detail = "not applicable on " + runtime.GOOS
		return c
	}

	out, err := exec.Command("powershell", "-NoProfile", "-Command",
		"Get-NetConnectionProfile | Where-Object { $_.IPv4Connectivity -ne 'Disconnected' } | Select-Object -First 1 -ExpandProperty NetworkCategory").Output()
	if err != nil {
		c.Status = "warn"
		c.Detail = "could not read the network profile"
		return c
	}

	profile := strings.TrimSpace(string(out))
	switch strings.ToLower(profile) {
	case "public":
		c.Status = "fail"
		c.Detail = "the network profile is Public, which blocks the media server"
		c.Fix = "Set the profile to Private, or add a firewall rule for the media port"
	case "private":
		c.Detail = "Private"
	case "domainauthenticated":
		c.Detail = "DomainAuthenticated"
	default:
		c.Detail = "unknown (" + profile + ")"
	}
	return c
}

// checkSSDPService reports whether the Windows SSDP Discovery Service is
// running.
//
// That service binds UDP 1900 and drains the NOTIFY messages, which some
// Samsung models rely on for discovery.
func (a *App) checkSSDPService() Check {
	c := Check{Name: "SSDP Discovery Service", Status: "ok"}

	if runtime.GOOS != "windows" {
		c.Detail = "not applicable on " + runtime.GOOS
		return c
	}

	out, err := exec.Command("powershell", "-NoProfile", "-Command",
		"Get-Service -Name SSDPDiscovery -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Status").Output()
	if err != nil {
		c.Status = "warn"
		c.Detail = "could not query the service"
		return c
	}

	status := strings.TrimSpace(string(out))
	if status == "" {
		c.Detail = "not installed"
		return c
	}
	if status == "Running" {
		c.Status = "warn"
		c.Detail = "running; it drains NOTIFY messages, so some Samsung TVs may not be discovered"
		c.Fix = "Stop-Service SSDPDiscovery; Set-Service SSDPDiscovery -StartupType Manual"
		return c
	}
	c.Detail = status
	return c
}

// checkFirewall reports whether an inbound rule exists for the media port.
func (a *App) checkFirewall() Check {
	c := Check{Name: "Firewall", Status: "ok"}

	if runtime.GOOS != "windows" {
		c.Detail = "not applicable on " + runtime.GOOS
		return c
	}

	_, port, err := net.SplitHostPort(a.httpAddr)
	if err != nil {
		port = "8080"
	}

	out, err := exec.Command("powershell", "-NoProfile", "-Command",
		fmt.Sprintf(`Get-NetFirewallRule -Enabled True -Direction Inbound -ErrorAction SilentlyContinue |
			Where-Object { $_.Action -eq 'Allow' } |
			Get-NetFirewallPortFilter -ErrorAction SilentlyContinue |
			Where-Object { $_.LocalPort -eq '%s' -or $_.LocalPort -eq 'Any' } |
			Select-Object -First 1 -ExpandProperty LocalPort`, port)).Output()
	if err != nil {
		c.Status = "warn"
		c.Detail = "could not query the firewall rules"
		return c
	}

	if strings.TrimSpace(string(out)) == "" {
		c.Status = "fail"
		c.Detail = "no inbound rule allows TCP " + port + "; the TV will not be able to fetch the file"
		c.Fix = fmt.Sprintf(
			"New-NetFirewallRule -DisplayName \"StreamCast Media\" -Direction Inbound "+
				"-Protocol TCP -LocalPort %s -Action Allow -Profile Private", port)
		return c
	}
	c.Detail = "an inbound rule allows TCP " + port
	return c
}

// checkReachability confirms the media server answers on the LAN address.
//
// A server that only answers on loopback cannot be reached by the TV, and
// the symptom is a silent "716 Resource not found" on the device.
func (a *App) checkReachability() Check {
	c := Check{Name: "LAN reachability", Status: "ok"}

	host := a.advertisedHost()
	if host == "127.0.0.1" || host == "::1" {
		c.Status = "fail"
		c.Detail = "the advertised address is loopback, which the TV cannot reach"
		c.Fix = "Set the host in the configuration, or connect to a network"
		return c
	}

	_, port, err := net.SplitHostPort(a.httpAddr)
	if err != nil {
		port = "8080"
	}

	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 3*time.Second)
	if err != nil {
		c.Status = "fail"
		c.Detail = "the media server is not answering on " + host + ":" + port
		c.Fix = "Check the firewall rule and the interface selection"
		return c
	}
	conn.Close()
	c.Detail = "answering on " + host + ":" + port
	return c
}

// Format renders the report for the terminal.
func (r *DoctorReport) Format() string {
	var b strings.Builder
	b.WriteString("StreamCast doctor — " + runtime.GOOS + "/" + runtime.GOARCH + "\n\n")

	for _, c := range r.Checks {
		marker := "[OK]  "
		switch c.Status {
		case "warn":
			marker = "[WARN]"
		case "fail":
			marker = "[FAIL]"
		}
		b.WriteString("  " + marker + " " + c.Name + ": " + c.Detail + "\n")
		if c.Fix != "" {
			b.WriteString("         To fix: " + c.Fix + "\n")
		}
	}

	b.WriteString("\n")
	switch {
	case r.Failures() > 0:
		b.WriteString(fmt.Sprintf("%d problem(s) found. The cast will not work until they are fixed.\n", r.Failures()))
	case r.Warnings() > 0:
		b.WriteString(fmt.Sprintf("%d warning(s). The cast should work, but check them if it does not.\n", r.Warnings()))
	default:
		b.WriteString("Everything looks good.\n")
	}
	return b.String()
}

// doctorExitCode returns the exit code for a report.
//
// A non-zero code lets a script or a first-run wizard gate on the result.
func (r *DoctorReport) doctorExitCode() int {
	if r.Failures() > 0 {
		return 9
	}
	return 0
}

// runDoctorCommand is the CLI entry point for the preflight.
func runDoctorCommand(ctx context.Context, a *App) int {
	report := a.Doctor(ctx)
	fmt.Print(report.Format())
	return report.doctorExitCode()
}
