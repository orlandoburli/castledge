package testsim

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// UPnP control error codes the emulator returns. They are the ones a sender
// actually has to recover from — see docs/PROTOCOLS.md §2.8.
const (
	errCodeInvalidAction      = 401
	errCodeInvalidArgs        = 402
	errCodeTransitionNotAvail = 701
	errCodeNoContents         = 702
	errCodeTransportLocked    = 705
	errCodeIllegalSeekTarget  = 714
	errCodeResourceNotFound   = 716
	errCodeInvalidInstanceID  = 718
)

const (
	soapEnvelopeNS     = "http://schemas.xmlsoap.org/soap/envelope/"
	soapEncodingStyle  = "http://schemas.xmlsoap.org/soap/encoding/"
	upnpControlErrorNS = "urn:schemas-upnp-org:control-1-0"

	deviceTypeMediaRenderer = "urn:schemas-upnp-org:device:MediaRenderer:1"

	avTransportServiceURN      = "urn:schemas-upnp-org:service:AVTransport:1"
	renderingControlServiceURN = "urn:schemas-upnp-org:service:RenderingControl:1"
	connectionManagerURN       = "urn:schemas-upnp-org:service:ConnectionManager:1"

	// maxSOAPBody caps an inbound SOAP request. CurrentURIMetaData carries a
	// whole DIDL-Lite document, so the cap is generous but not unbounded.
	maxSOAPBody = 1 << 20
)

// upnpError is a UPnP control error, rendered as a SOAP fault.
type upnpError struct {
	Code        int
	Description string
}

func (e *upnpError) Error() string {
	return fmt.Sprintf("UPnP error %d: %s", e.Code, e.Description)
}

// soapRequest is a decoded SOAP action invocation.
type soapRequest struct {
	// Action is the UPnP action name, e.g. "SetAVTransportURI".
	Action string

	// ServiceType is the service URN the action was addressed to.
	ServiceType string

	// Args holds the action's input arguments by element name.
	Args map[string]string
}

// soapArg is one output argument of a SOAP response. A slice keeps the
// response order stable, which matters for byte-comparing transcripts.
type soapArg struct {
	Name  string
	Value string
}

// parseSOAPRequest decodes a SOAP 1.1 envelope plus the SOAPAction header.
//
// The header wins when both are present: it is what UPnP says to dispatch on,
// and some control points send a body whose namespace does not match the
// service they meant.
func parseSOAPRequest(soapActionHeader string, body []byte) (*soapRequest, error) {
	req := &soapRequest{Args: make(map[string]string)}

	dec := xml.NewDecoder(bytes.NewReader(body))
	// state: 0 = before <Body>, 1 = inside <Body>, 2 = inside the action
	// element, 3 = inside one of its arguments.
	const (
		beforeBody = iota
		inBody
		inAction
		inArg
	)
	state := beforeBody
	argDepth := 0
	currentArg := ""
	var argValue strings.Builder

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode SOAP envelope: %w", err)
		}

		switch t := tok.(type) {
		case xml.StartElement:
			switch state {
			case beforeBody:
				if t.Name.Local == "Body" {
					state = inBody
				}
			case inBody:
				req.Action = t.Name.Local
				req.ServiceType = t.Name.Space
				state = inAction
			case inAction:
				currentArg = t.Name.Local
				argValue.Reset()
				argDepth = 1
				state = inArg
			case inArg:
				// Nested markup inside an argument (a sender that failed to
				// escape its DIDL, say) must not end the argument early.
				argDepth++
			}
		case xml.CharData:
			if state == inArg && argDepth == 1 {
				argValue.Write(t)
			}
		case xml.EndElement:
			switch state {
			case inArg:
				argDepth--
				if argDepth > 0 {
					continue
				}
				req.Args[currentArg] = argValue.String()
				state = inAction
			case inAction:
				state = inBody
			case inBody:
				if t.Name.Local == "Body" {
					state = beforeBody
				}
			}
		}
	}

	if service, action, ok := parseSOAPActionHeader(soapActionHeader); ok {
		req.Action = action
		req.ServiceType = service
	}

	if req.Action == "" {
		return nil, fmt.Errorf("no SOAP action in envelope")
	}
	return req, nil
}

// parseSOAPActionHeader splits the SOAPAction header, whose value is
// `"<service-urn>#<Action>"` — optionally quoted, optionally with whitespace.
func parseSOAPActionHeader(header string) (service, action string, ok bool) {
	header = strings.TrimSpace(header)
	header = strings.Trim(header, `"`)
	if header == "" {
		return "", "", false
	}
	idx := strings.LastIndex(header, "#")
	if idx < 0 {
		return "", "", false
	}
	service = strings.TrimSpace(header[:idx])
	action = strings.TrimSpace(header[idx+1:])
	if action == "" {
		return "", "", false
	}
	return service, action, true
}

// writeSOAPResponse writes a successful SOAP action response.
func writeSOAPResponse(w http.ResponseWriter, serviceType, action string, args []soapArg) {
	if serviceType == "" {
		serviceType = avTransportServiceURN
	}

	var b bytes.Buffer
	b.WriteString(xml.Header)
	fmt.Fprintf(&b, `<s:Envelope xmlns:s="%s" s:encodingStyle="%s"><s:Body><u:%s xmlns:u="%s">`,
		soapEnvelopeNS, soapEncodingStyle, action, serviceType)
	for _, arg := range args {
		b.WriteString("<" + arg.Name + ">")
		writeEscaped(&b, arg.Value)
		b.WriteString("</" + arg.Name + ">")
	}
	fmt.Fprintf(&b, "</u:%s></s:Body></s:Envelope>", action)

	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	w.Header().Set("Server", samsungServerHeader)
	w.Header().Set("Content-Length", fmt.Sprint(b.Len()))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b.Bytes())
}

// writeSOAPFault writes a UPnP error in the standard fault shape. UPnP
// requires HTTP 500 for a fault even though the request was well-formed, so
// senders must not treat the status alone as a transport failure.
func writeSOAPFault(w http.ResponseWriter, code int, description string) {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	fmt.Fprintf(&b, `<s:Envelope xmlns:s="%s" s:encodingStyle="%s"><s:Body><s:Fault>`,
		soapEnvelopeNS, soapEncodingStyle)
	b.WriteString(`<faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail>`)
	fmt.Fprintf(&b, `<UPnPError xmlns="%s"><errorCode>%d</errorCode><errorDescription>`, upnpControlErrorNS, code)
	writeEscaped(&b, description)
	b.WriteString(`</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`)

	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	w.Header().Set("Server", samsungServerHeader)
	w.Header().Set("Content-Length", fmt.Sprint(b.Len()))
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = w.Write(b.Bytes())
}

// writeEscaped writes XML-escaped text into b.
func writeEscaped(b *bytes.Buffer, s string) {
	// xml.EscapeText only fails on a writer error, and bytes.Buffer does not
	// produce one.
	_ = xml.EscapeText(b, []byte(s))
}
