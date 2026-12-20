//go:build linux

package ssdp

import "syscall"

// unixReusePort is SO_REUSEPORT on Linux.
const unixReusePort = syscall.SO_REUSEPORT
