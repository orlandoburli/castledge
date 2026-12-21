package description

import (
	"strings"
	"testing"
)

// TestParse checks a normal Samsung description is parsed.
func TestParse(t *testing.T) {
	xml := `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0"
      xmlns:dlna="urn:schemas-dlna-org:device-1-0">
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
    <friendlyName>[TV] Living Room</friendlyName>
    <manufacturer>Samsung Electronics</manufacturer>
    <modelName>QN90B</modelName>
    <modelDescription>Samsung TV DMR</modelDescription>
    <UDN>uuid:8c8f9c52-1f3d-4e2a-9b77-2a5c9d1e4f30</UDN>
    <dlna:X_DLNADOC>DMR-1.50</dlna:X_DLNADOC>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
        <serviceId>urn:upnp-org:serviceId:AVTransport</serviceId>
        <SCPDURL>/dmr/AVTransport/AVTransport.xml</SCPDURL>
        <controlURL>/dmr/AVTransport/control</controlURL>
        <eventSubURL>/dmr/AVTransport/event</eventSubURL>
      </service>
      <service>
        <serviceType>urn:schemas-upnp-org:service:RenderingControl:1</serviceType>
        <controlURL>/dmr/RenderingControl/control</controlURL>
      </service>
      <service>
        <serviceType>urn:schemas-upnp-org:service:ConnectionManager:1</serviceType>
        <controlURL>/dmr/ConnectionManager/control</controlURL>
      </service>
    </serviceList>
  </device>
</root>`

	dev, err := Parse([]byte(xml), "http://192.168.1.50:9197/dmr/description.xml")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if dev.UDN != "uuid:8c8f9c52-1f3d-4e2a-9b77-2a5c9d1e4f30" {
		t.Errorf("UDN = %q", dev.UDN)
	}
	if dev.FriendlyName != "[TV] Living Room" {
		t.Errorf("FriendlyName = %q", dev.FriendlyName)
	}
	if dev.Manufacturer != "Samsung Electronics" {
		t.Errorf("Manufacturer = %q", dev.Manufacturer)
	}
	if dev.Model != "QN90B" {
		t.Errorf("Model = %q", dev.Model)
	}
	if dev.DlnaDoc != "DMR-1.50" {
		t.Errorf("DlnaDoc = %q", dev.DlnaDoc)
	}
	if len(dev.Services) != 3 {
		t.Fatalf("got %d services, want 3", len(dev.Services))
	}

	av, ok := dev.FindService("AVTransport")
	if !ok {
		t.Fatal("FindService(AVTransport) failed")
	}
	if av.ControlURL != "/dmr/AVTransport/control" {
		t.Errorf("AVTransport controlURL = %q", av.ControlURL)
	}
	if av.EventSubURL != "/dmr/AVTransport/event" {
		t.Errorf("AVTransport eventSubURL = %q", av.EventSubURL)
	}

	if !dev.HasService("RenderingControl") {
		t.Error("HasService(RenderingControl) = false")
	}
	if !dev.HasService("ConnectionManager") {
		t.Error("HasService(ConnectionManager) = false")
	}
}

// TestParseLGDescription checks an LG description with UUID-scoped control
// URLs is parsed.
//
// LG embeds the device UUID in its control paths, so they can never be
// hardcoded.
func TestParseLGDescription(t *testing.T) {
	xml := `<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
    <friendlyName>[LG] webOS TV UF7300</friendlyName>
    <manufacturer>LG Electronics.</manufacturer>
    <modelDescription>LG WebOSTV DMRplus</modelDescription>
    <UDN>uuid:abc-123</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
        <controlURL>/AVTransport/abc-123/control.xml</controlURL>
      </service>
    </serviceList>
  </device>
</root>`

	dev, err := Parse([]byte(xml), "http://192.168.1.51:1164/rootDesc.xml")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	av, ok := dev.FindService("AVTransport")
	if !ok {
		t.Fatal("FindService(AVTransport) failed")
	}
	if av.ControlURL != "/AVTransport/abc-123/control.xml" {
		t.Errorf("controlURL = %q, want the UUID-scoped path", av.ControlURL)
	}
}

// TestParseRejectsMissingUDN checks a description without a UDN is refused.
//
// Without a UDN there is no stable identity, so the device could not be
// tracked.
func TestParseRejectsMissingUDN(t *testing.T) {
	xml := `<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device><friendlyName>No UDN</friendlyName></device>
</root>`
	if _, err := Parse([]byte(xml), "http://x/"); err == nil {
		t.Error("Parse accepted a description with no UDN")
	}
}

// TestParseRejectsExternalEntities checks the parser is hardened.
//
// A device description is fetched from a device on the LAN, so it is
// untrusted input. An XXE payload must not make the parser resolve an
// entity.
func TestParseRejectsExternalEntities(t *testing.T) {
	xxe := `<?xml version="1.0"?>
<!DOCTYPE root [
  <!ENTITY xxe SYSTEM "file:///etc/passwd">
]>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <friendlyName>&xxe;</friendlyName>
    <UDN>uuid:abc</UDN>
  </device>
</root>`

	dev, err := Parse([]byte(xxe), "http://x/")
	if err == nil {
		// If it parsed, the entity must not have been expanded.
		if strings.Contains(dev.FriendlyName, "root:") {
			t.Fatal("the external entity was expanded")
		}
	}
}

// TestParseRejectsGarbage checks malformed XML is refused.
func TestParseRejectsGarbage(t *testing.T) {
	for _, bad := range []string{
		"not xml at all",
		"<root><device>",
		"",
	} {
		if _, err := Parse([]byte(bad), "http://x/"); err == nil {
			t.Errorf("Parse accepted %q", bad)
		}
	}
}

// TestParseRealSamsungQ80 checks the description a real Q80 serves.
//
// The device serves its description at the bare path "/dmr", with control
// URLs of the form "/upnp/control/<ServiceName>1". This is why control
// URLs are always read from the document and never constructed.
func TestParseRealSamsungQ80(t *testing.T) {
	xml := `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0" xmlns:pnpx="http://schemas.microsoft.com/windows/pnpx/2005/11" xmlns:df="http://schemas.microsoft.com/windows/2008/09/devicefoundation" xmlns:sec="http://www.sec.co.kr/dlna">
  <specVersion><major>1</major><minor>0</minor></specVersion>
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
    <pnpx:X_compatibleId>MS_DigitalMediaDeviceClass_DMR_V001</pnpx:X_compatibleId>
    <df:X_deviceCategory>Display.TV.LCD Multimedia.DMR</df:X_deviceCategory>
    <dlna:X_DLNADOC xmlns:dlna="urn:schemas-dlna-org:device-1-0">DMR-1.50</dlna:X_DLNADOC>
    <friendlyName>[TV] Samsung Q80 Series (55)</friendlyName>
    <manufacturer>Samsung Electronics</manufacturer>
    <modelDescription>Samsung TV DMR</modelDescription>
    <modelName>QN55Q80TAGXZD</modelName>
    <modelNumber>AllShare1.0</modelNumber>
    <UDN>uuid:856499bd-7e25-484b-96c7-9ed36cab0665</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:RenderingControl:1</serviceType>
        <controlURL>/upnp/control/RenderingControl1</controlURL>
        <eventSubURL>/upnp/event/RenderingControl1</eventSubURL>
      </service>
      <service>
        <serviceType>urn:schemas-upnp-org:service:ConnectionManager:1</serviceType>
        <controlURL>/upnp/control/ConnectionManager1</controlURL>
        <eventSubURL>/upnp/event/ConnectionManager1</eventSubURL>
      </service>
      <service>
        <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
        <controlURL>/upnp/control/AVTransport1</controlURL>
        <eventSubURL>/upnp/event/AVTransport1</eventSubURL>
      </service>
    </serviceList>
  </device>
</root>`

	dev, err := Parse([]byte(xml), "http://192.168.1.50:9197/dmr")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if dev.UDN != "uuid:856499bd-7e25-484b-96c7-9ed36cab0665" {
		t.Errorf("UDN = %q", dev.UDN)
	}
	if dev.FriendlyName != "[TV] Samsung Q80 Series (55)" {
		t.Errorf("FriendlyName = %q", dev.FriendlyName)
	}
	if dev.Model != "QN55Q80TAGXZD" {
		t.Errorf("Model = %q", dev.Model)
	}
	if dev.DlnaDoc != "DMR-1.50" {
		t.Errorf("DlnaDoc = %q", dev.DlnaDoc)
	}
	if len(dev.Services) != 3 {
		t.Fatalf("got %d services, want 3", len(dev.Services))
	}

	av, ok := dev.FindService("AVTransport")
	if !ok {
		t.Fatal("FindService(AVTransport) failed")
	}
	if av.ControlURL != "/upnp/control/AVTransport1" {
		t.Errorf("AVTransport controlURL = %q", av.ControlURL)
	}
	if av.EventSubURL != "/upnp/event/AVTransport1" {
		t.Errorf("AVTransport eventSubURL = %q", av.EventSubURL)
	}
}
