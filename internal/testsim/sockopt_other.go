//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package testsim

import (
	"errors"
	"net"
)

// errUnsupportedPlatform reports that this platform's socket options were not
// implemented. The emulator still works — it degrades to a unicast-only SSDP
// responder plus a NOTIFY broadcaster — but the caller is told, because a
// silently swallowed socket-setup failure is the classic "discovery just
// doesn't work" bug (docs/PROTOCOLS.md §2.1.4).
var errUnsupportedPlatform = errors.New("testsim: socket options are not implemented on this platform")

// setReuseOptions is a no-op on platforms without a known reuse option.
func setReuseOptions(uintptr) error { return errUnsupportedPlatform }

// joinMulticastGroup cannot be implemented portably without a platform
// syscall wrapper, so it always fails and is recorded as a warning.
func joinMulticastGroup(uintptr, net.IP, net.IP) error { return errUnsupportedPlatform }
