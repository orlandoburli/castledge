package registry

import (
	"testing"
	"time"
)

// TestUpsertAddsDevice checks a new device is stored.
func TestUpsertAddsDevice(t *testing.T) {
	r := New()
	r.Upsert(&Device{
		ID:        "uuid:abc",
		Name:      "[TV] Living Room",
		Address:   "192.168.1.50",
		Protocols: []Protocol{ProtocolDLNA},
	})

	if r.Len() != 1 {
		t.Fatalf("Len = %d, want 1", r.Len())
	}
	d, ok := r.Get("uuid:abc")
	if !ok {
		t.Fatal("Get did not find the device")
	}
	if d.Name != "[TV] Living Room" {
		t.Errorf("Name = %q", d.Name)
	}
}

// TestUpsertMergesProtocols checks a device seen on two protocols is one
// device, not two.
//
// A TV that supports both DLNA and Cast advertises itself twice. Keying by
// address would produce duplicates; keying by identity must merge them.
func TestUpsertMergesProtocols(t *testing.T) {
	r := New()
	r.Upsert(&Device{
		ID:        "uuid:abc",
		Name:      "[TV] Living Room",
		Address:   "192.168.1.50",
		Protocols: []Protocol{ProtocolDLNA},
	})
	r.Upsert(&Device{
		ID:        "uuid:abc",
		Address:   "192.168.1.50",
		Protocols: []Protocol{ProtocolCast},
	})

	if r.Len() != 1 {
		t.Fatalf("Len = %d, want 1 (the device must merge)", r.Len())
	}
	d, _ := r.Get("uuid:abc")
	if !d.Supports(ProtocolDLNA) {
		t.Error("the merged device lost DLNA")
	}
	if !d.Supports(ProtocolCast) {
		t.Error("the merged device lost Cast")
	}
	// The name learned first must survive.
	if d.Name != "[TV] Living Room" {
		t.Errorf("Name = %q, want it preserved", d.Name)
	}
}

// TestUpsertWithoutIDIsIgnored checks a device with no identity is dropped.
//
// Without a UDN there is nothing stable to key on, and an address-only
// device would reappear as a duplicate after a DHCP renewal.
func TestUpsertWithoutIDIsIgnored(t *testing.T) {
	r := New()
	r.Upsert(&Device{Address: "192.168.1.50"})
	if r.Len() != 0 {
		t.Errorf("Len = %d, want 0", r.Len())
	}
}

// TestUpsertUpdatesAddress checks a changed address is taken.
func TestUpsertUpdatesAddress(t *testing.T) {
	r := New()
	r.Upsert(&Device{ID: "uuid:abc", Address: "192.168.1.50"})
	r.Upsert(&Device{ID: "uuid:abc", Address: "192.168.1.77"})

	d, _ := r.Get("uuid:abc")
	if d.Address != "192.168.1.77" {
		t.Errorf("Address = %q, want the new address", d.Address)
	}
}

// TestRemove checks a device can be dropped, which is what a byebye
// notification triggers.
func TestRemove(t *testing.T) {
	r := New()
	r.Upsert(&Device{ID: "uuid:abc"})
	r.Remove("uuid:abc")
	if r.Len() != 0 {
		t.Errorf("Len = %d, want 0", r.Len())
	}
}

// TestListIsNewestFirst checks the ordering.
func TestListIsNewestFirst(t *testing.T) {
	r := New()
	r.Upsert(&Device{ID: "uuid:old"})
	time.Sleep(2 * time.Millisecond)
	r.Upsert(&Device{ID: "uuid:new"})

	list := r.List()
	if len(list) != 2 {
		t.Fatalf("List returned %d devices, want 2", len(list))
	}
	if list[0].ID != "uuid:new" {
		t.Errorf("List()[0].ID = %q, want the most recently seen first", list[0].ID)
	}
}

// TestSetState checks the playback state is updated.
func TestSetState(t *testing.T) {
	r := New()
	r.Upsert(&Device{ID: "uuid:abc"})
	r.SetState("uuid:abc", StatePlaying)

	d, _ := r.Get("uuid:abc")
	if d.State != StatePlaying {
		t.Errorf("State = %q, want %q", d.State, StatePlaying)
	}
}
