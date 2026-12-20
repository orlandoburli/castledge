//go:build darwin

package ssdp

// unixReusePort is SO_REUSEPORT on macOS.
//
// It is exposed through a helper because the constant lives in a
// platform-specific syscall file, and setting it is best-effort: not every
// macOS version has it, and the primary listener usually binds first.
const unixReusePort = 0x0200
