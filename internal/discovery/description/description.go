// Package description parses UPnP device description documents.
//
// The parser is hardened against hostile input: no external entity
// resolution, no DTD processing, and a size limit. A device description is
// fetched from a device on the LAN, so it is untrusted input.
package description

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// MaxSize is the largest description document accepted.
const MaxSize = 512 * 1024

// Device is the parsed root device.
type Device struct {
	// UDN is the unique device name. It is the stable identity.
	UDN string

	// FriendlyName is the display name.
	FriendlyName string

	// Manufacturer and Model identify the device.
	Manufacturer     string
	Model            string
	ModelNumber      string
	ModelDescription string

	// DeviceType is the UPnP device type URN.
	DeviceType string

	// DlnaDoc is the DLNA DMR conformance level, e.g. "DMR-1.50".
	DlnaDoc string

	// Services are the control endpoints the sender can talk to.
	Services []Service

	// Location is the URL the description was fetched from.
	Location string
}

// Service is one UPnP service of the device.
type Service struct {
	// ServiceType is the service type URN, e.g.
	// "urn:schemas-upnp-org:service:AVTransport:1".
	ServiceType string

	// ServiceID identifies the service instance.
	ServiceID string

	// ControlURL is the SOAP control endpoint, relative to the
	// description's base URL.
	ControlURL string

	// EventSubURL is the GENA subscription endpoint.
	EventSubURL string

	// SCPDURL is the service contract document.
	SCPDURL string
}

// FindService returns the service with the given type URN.
//
// The suffix is matched loosely: a device may advertise
// "urn:schemas-upnp-org:service:AVTransport:1" or a vendor variant.
func (d *Device) FindService(shortName string) (Service, bool) {
	for _, s := range d.Services {
		if strings.Contains(s.ServiceType, shortName) {
			return s, true
		}
	}
	return Service{}, false
}

// HasService reports whether the device advertises the named service.
func (d *Device) HasService(shortName string) bool {
	_, ok := d.FindService(shortName)
	return ok
}

// xmlRoot mirrors the UPnP description schema.
type xmlRoot struct {
	XMLName xml.Name `xml:"root"`
	Device  struct {
		DeviceType       string `xml:"deviceType"`
		FriendlyName     string `xml:"friendlyName"`
		Manufacturer     string `xml:"manufacturer"`
		ModelName        string `xml:"modelName"`
		ModelNumber      string `xml:"modelNumber"`
		ModelDescription string `xml:"modelDescription"`
		UDN              string `xml:"UDN"`
		DlnaDoc          string `xml:"http://schemas-dlna-org/device-1-0 X_DLNADOC"`
		// DLNADoc is a fallback for renderers that declare the dlna
		// prefix without binding it to a namespace.
		DLNADoc     string      `xml:"X_DLNADOC"`
		ServiceList serviceList `xml:"serviceList"`
	} `xml:"device"`
}

// xmlService is one service inside a serviceList.
type xmlService struct {
	ServiceType string `xml:"serviceType"`
	ServiceID   string `xml:"serviceId"`
	SCPDURL     string `xml:"SCPDURL"`
	ControlURL  string `xml:"controlURL"`
	EventSubURL string `xml:"eventSubURL"`
}

// serviceList is the list of services a device exposes.
//
// It needs a custom unmarshaler. The elements are wrapped in a <service>
// tag, and Go's decoder would otherwise match the first <service> as the
// whole list, silently dropping the rest — which is how a renderer ends up
// appearing to have only AVTransport and no RenderingControl.
type serviceList []xmlService

// UnmarshalXML decodes the <service> children of a serviceList.
func (l *serviceList) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local != "service" {
				continue
			}
			var svc xmlService
			if err := d.DecodeElement(&svc, &t); err != nil {
				return err
			}
			*l = append(*l, svc)
		case xml.EndElement:
			if t.Name.Local == start.Name.Local {
				return nil
			}
		}
	}
}

// firstNonEmpty returns the first non-empty string.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// Fetch retrieves and parses a device description document.
func Fetch(ctx context.Context, client *http.Client, location string) (*Device, error) {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return nil, fmt.Errorf("build request for %s: %w", location, err)
	}
	// Some renderers are picky about the User-Agent. The SEC_ substring
	// is what some Samsung firmware looks for.
	req.Header.Set("User-Agent", "StreamCast/0.1 UPnP/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", location, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: unexpected status %s", location, resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxSize))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", location, err)
	}

	dev, err := Parse(body, location)
	if err != nil {
		return nil, err
	}
	return dev, nil
}

// Parse parses a device description document.
//
// The XML decoder is configured so that a hostile document cannot make it
// fetch a URL, resolve an entity, or expand into gigabytes.
func Parse(body []byte, location string) (*Device, error) {
	dec := xml.NewDecoder(strings.NewReader(string(body)))
	// No external entities, no DTDs.
	dec.Strict = true
	dec.Entity = xml.HTMLEntity
	dec.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
		// Only UTF-8 is accepted; anything else is an error rather than
		// a silent mis-parse.
		if strings.EqualFold(charset, "utf-8") || strings.EqualFold(charset, "us-ascii") {
			return input, nil
		}
		return nil, fmt.Errorf("unsupported charset %q", charset)
	}

	var root xmlRoot
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("parse %s: %w", location, err)
	}

	d := &Device{
		UDN:              strings.TrimSpace(root.Device.UDN),
		FriendlyName:     strings.TrimSpace(root.Device.FriendlyName),
		Manufacturer:     strings.TrimSpace(root.Device.Manufacturer),
		Model:            strings.TrimSpace(root.Device.ModelName),
		ModelNumber:      strings.TrimSpace(root.Device.ModelNumber),
		ModelDescription: strings.TrimSpace(root.Device.ModelDescription),
		DeviceType:       strings.TrimSpace(root.Device.DeviceType),
		DlnaDoc:          firstNonEmpty(root.Device.DlnaDoc, root.Device.DLNADoc),
		Location:         location,
	}

	for _, s := range root.Device.ServiceList {
		d.Services = append(d.Services, Service{
			ServiceType: strings.TrimSpace(s.ServiceType),
			ServiceID:   strings.TrimSpace(s.ServiceID),
			ControlURL:  strings.TrimSpace(s.ControlURL),
			EventSubURL: strings.TrimSpace(s.EventSubURL),
			SCPDURL:     strings.TrimSpace(s.SCPDURL),
		})
	}

	if d.UDN == "" {
		return nil, fmt.Errorf("parse %s: device has no UDN", location)
	}
	return d, nil
}
