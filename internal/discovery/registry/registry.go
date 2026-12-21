// Package registry holds the discovered devices.
//
// Identity is the stable device identifier — the UDN for DLNA, the Cast
// device ID for Cast — never the IP address. An address changes when DHCP
// renews, and the same device can resolve to different address forms from
// different interfaces, which produces duplicate entries.
package registry

import (
	"sync"
	"time"

	"github.com/orlandoburli/castledge/internal/discovery/description"
)

// Protocol identifies how a device is driven.
type Protocol string

const (
	// ProtocolDLNA is UPnP AV over SOAP.
	ProtocolDLNA Protocol = "dlna"

	// ProtocolCast is Google Cast v2.
	ProtocolCast Protocol = "cast"

	// ProtocolAirPlay is AirPlay video.
	ProtocolAirPlay Protocol = "airplay"
)

// Device is a discovered renderer.
type Device struct {
	// ID is the stable identity: the UDN for DLNA, the Cast device ID
	// for Cast.
	ID string

	// Name is the friendly name, or a user-set alias.
	Name string

	// Manufacturer and Model identify the device.
	Manufacturer string
	Model        string

	// Address is the device's IP address.
	Address string

	// Port is the port its services are on.
	Port int

	// Protocols lists the protocols the device supports.
	Protocols []Protocol

	// Description is the parsed UPnP device description, when the device
	// speaks DLNA.
	Description *description.Device

	// SinkProtocolInfo is the renderer's advertised Sink list from
	// ConnectionManager.GetProtocolInfo.
	//
	// It is advisory only. Renderers routinely mislist formats —
	// declaring profiles they cannot decode and omitting ones they can.
	SinkProtocolInfo string

	// State is the last known playback state.
	State State

	// LastSeen is when the device was last heard from.
	LastSeen time.Time

	// Favourite marks a device the user pinned.
	Favourite bool
}

// State is a renderer's playback state.
type State string

const (
	StateIdle    State = "idle"
	StatePlaying State = "playing"
	StatePaused  State = "paused"
	StateUnknown State = "unknown"
)

// Supports reports whether the device speaks the given protocol.
func (d *Device) Supports(p Protocol) bool {
	for _, have := range d.Protocols {
		if have == p {
			return true
		}
	}
	return false
}

// Registry stores devices by their stable identity.
type Registry struct {
	mu      sync.RWMutex
	devices map[string]*Device
}

// New returns an empty registry.
func New() *Registry {
	return &Registry{devices: make(map[string]*Device)}
}

// Upsert inserts or updates a device.
//
// The identity is the UDN when known, falling back to the address. A device
// seen on a second protocol is merged into the existing record rather than
// added as a duplicate.
func (r *Registry) Upsert(d *Device) {
	if d.ID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	existing, ok := r.devices[d.ID]
	if !ok {
		d.LastSeen = time.Now()
		r.devices[d.ID] = d
		return
	}

	// Merge: keep what we knew, take what is new.
	existing.LastSeen = time.Now()
	if d.Name != "" {
		existing.Name = d.Name
	}
	if d.Manufacturer != "" {
		existing.Manufacturer = d.Manufacturer
	}
	if d.Model != "" {
		existing.Model = d.Model
	}
	if d.Address != "" {
		existing.Address = d.Address
	}
	if d.Port != 0 {
		existing.Port = d.Port
	}
	if d.Description != nil {
		existing.Description = d.Description
	}
	if d.SinkProtocolInfo != "" {
		existing.SinkProtocolInfo = d.SinkProtocolInfo
	}
	for _, p := range d.Protocols {
		if !existing.Supports(p) {
			existing.Protocols = append(existing.Protocols, p)
		}
	}
}

// Get returns a device by ID.
func (r *Registry) Get(id string) (*Device, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.devices[id]
	return d, ok
}

// List returns all devices, most recently seen first.
func (r *Registry) List() []*Device {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Device, 0, len(r.devices))
	for _, d := range r.devices {
		out = append(out, d)
	}
	sortByLastSeen(out)
	return out
}

// Remove drops a device, used when a byebye notification arrives.
func (r *Registry) Remove(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.devices, id)
}

// SetState updates a device's playback state.
func (r *Registry) SetState(id string, s State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if d, ok := r.devices[id]; ok {
		d.State = s
	}
}

// Len returns the number of known devices.
func (r *Registry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.devices)
}

// sortByLastSeen orders devices newest first.
func sortByLastSeen(devices []*Device) {
	for i := 1; i < len(devices); i++ {
		for j := i; j > 0 && devices[j].LastSeen.After(devices[j-1].LastSeen); j-- {
			devices[j], devices[j-1] = devices[j-1], devices[j]
		}
	}
}
