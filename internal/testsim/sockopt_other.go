//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package testsim

import "net"

// setReuseOptions is a no-op on platforms without a known reuse option.
func setReuseOptions(uintptr) error { return errUnsupportedPlatform }

// joinMulticastGroup cannot be implemented portably without a platform
// syscall wrapper, so it always fails and is recorded as a warning.
func joinMulticastGroup(uintptr, net.IP, net.IP) error { return errUnsupportedPlatform }

// setMulticastInterface is unsupported here; NOTIFY then falls back to
// whatever the kernel picks.
func setMulticastInterface(uintptr, net.IP) error { return errUnsupportedPlatform }

// setMulticastTTL is unsupported here.
func setMulticastTTL(uintptr, int) error { return errUnsupportedPlatform }

// setMulticastLoopback is unsupported here.
func setMulticastLoopback(uintptr, bool) error { return errUnsupportedPlatform }
