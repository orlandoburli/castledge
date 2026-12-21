//go:build linux

package ssdp

// unixReusePort is SO_REUSEPORT on Linux.
//
// The standard syscall package does not define it, so the value comes from
// the kernel headers. It is 15 on Linux for every architecture.
const unixReusePort = 15
