package testsim

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
)

// Service names, used to build the control and event paths advertised in the
// device description.
const (
	serviceAVTransport      = "AVTransport"
	serviceRenderingControl = "RenderingControl"
	serviceConnectionMgr    = "ConnectionManager"
)

// serviceDefs are the services a Samsung DMR advertises, in the order a real
// device lists them.
var serviceDefs = []struct {
	Name        string
	ServiceType string
	ServiceID   string
}{
	{serviceAVTransport, avTransportServiceURN, "urn:upnp-org:serviceId:AVTransport"},
	{serviceRenderingControl, renderingControlServiceURN, "urn:upnp-org:serviceId:RenderingControl"},
	{serviceConnectionMgr, connectionManagerURN, "urn:upnp-org:serviceId:ConnectionManager"},
}

// serviceControlPath returns the SOAP control path for a service.
//
// AVTransport uses the configured ControlPath; the other two mirror it so a
// test that overrides the path does not end up advertising URLs the emulator
// does not serve.
func (e *Emulator) serviceControlPath(service string) string {
	if service == serviceAVTransport {
		return e.cfg.ControlPath
	}
	if derived := strings.Replace(e.cfg.ControlPath, serviceAVTransport, service, 1); derived != e.cfg.ControlPath {
		return derived
	}
	return "/dmr/" + service + "/control"
}

// serviceEventPath returns the GENA event path for a service.
func (e *Emulator) serviceEventPath(service string) string {
	control := e.serviceControlPath(service)
	if strings.HasSuffix(control, "/control") {
		return strings.TrimSuffix(control, "/control") + "/event"
	}
	return control + "/event"
}

// descriptionXML renders the Samsung-shaped UPnP device description.
//
// The shape matters: a sender is expected to take the control URLs from here
// rather than hardcoding them (docs/PROTOCOLS.md §2.2), and the
// dlna:X_DLNADOC element is what marks the device as a DLNA 1.5 renderer.
func (e *Emulator) descriptionXML() []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0"?>` + "\n")
	b.WriteString(`<root xmlns="urn:schemas-upnp-org:device-1-0" xmlns:dlna="urn:schemas-dlna-org:device-1-0" xmlns:sec="http://www.sec.co.kr/">` + "\n")
	b.WriteString("  <specVersion><major>1</major><minor>0</minor></specVersion>\n")
	b.WriteString("  <device>\n")
	writeElement(&b, "  ", "deviceType", deviceTypeMediaRenderer)
	writeElement(&b, "  ", "friendlyName", e.cfg.FriendlyName)
	writeElement(&b, "  ", "manufacturer", "Samsung Electronics")
	writeElement(&b, "  ", "manufacturerURL", "http://www.samsung.com")
	writeElement(&b, "  ", "modelDescription", "Samsung TV DMR")
	writeElement(&b, "  ", "modelName", e.cfg.ModelName)
	writeElement(&b, "  ", "modelNumber", e.cfg.ModelName)
	writeElement(&b, "  ", "modelURL", "http://www.samsung.com")
	writeElement(&b, "  ", "serialNumber", strings.TrimPrefix(e.cfg.UDN, "uuid:"))
	writeElement(&b, "  ", "UDN", e.cfg.UDN)
	b.WriteString("    <dlna:X_DLNADOC>DMR-1.50</dlna:X_DLNADOC>\n")
	b.WriteString("    <serviceList>\n")
	for _, svc := range serviceDefs {
		b.WriteString("      <service>\n")
		writeElement(&b, "        ", "serviceType", svc.ServiceType)
		writeElement(&b, "        ", "serviceId", svc.ServiceID)
		writeElement(&b, "        ", "SCPDURL", "/dmr/"+svc.Name+"/scpd.xml")
		writeElement(&b, "        ", "controlURL", e.serviceControlPath(svc.Name))
		writeElement(&b, "        ", "eventSubURL", e.serviceEventPath(svc.Name))
		b.WriteString("      </service>\n")
	}
	b.WriteString("    </serviceList>\n")
	b.WriteString("  </device>\n")
	b.WriteString("</root>\n")
	return b.Bytes()
}

// writeElement writes one indented, escaped XML element.
func writeElement(b *bytes.Buffer, indent, name, value string) {
	b.WriteString(indent)
	b.WriteString("<" + name + ">")
	writeEscaped(b, value)
	b.WriteString("</" + name + ">\n")
}

// handleDescription serves the device description document.
func (e *Emulator) handleDescription(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body := e.descriptionXML()
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	w.Header().Set("Server", samsungServerHeader)
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}
