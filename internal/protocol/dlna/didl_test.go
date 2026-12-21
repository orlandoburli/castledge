package dlna

import (
	"strings"
	"testing"
)

// TestBuildDIDL checks the metadata document a renderer receives.
//
// The structure matters: a renderer that cannot parse the DIDL-Lite ignores
// the media entirely.
func TestBuildDIDL(t *testing.T) {
	opts := DIDLOptions{
		Title:           "Arrival & Co: <Special>",
		URI:             "http://192.168.1.10:8080/m/tok/res",
		ContentType:     "video/mp4",
		SizeBytes:       1073741824,
		DurationSeconds: 7200.5,
	}

	didl := BuildDIDL(opts)

	// The root element must carry the three required namespaces.
	for _, ns := range []string{
		`xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"`,
		`xmlns:dc="http://purl.org/dc/elements/1.1/"`,
		`xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"`,
	} {
		if !strings.Contains(didl, ns) {
			t.Errorf("DIDL is missing %s\n%s", ns, didl)
		}
	}

	// id and parentID are required attributes on <item>.
	if !strings.Contains(didl, `<item id="0" parentID="0" restricted="1">`) {
		t.Errorf("DIDL is missing the required item attributes\n%s", didl)
	}

	// The title must be escaped, not raw.
	if strings.Contains(didl, "<Special>") {
		t.Errorf("DIDL did not escape the title\n%s", didl)
	}
	if !strings.Contains(didl, "&amp;") {
		t.Errorf("DIDL did not escape the ampersand\n%s", didl)
	}

	// The res element carries the size and duration.
	if !strings.Contains(didl, `size="1073741824"`) {
		t.Errorf("DIDL is missing the res size\n%s", didl)
	}
	if !strings.Contains(didl, `duration="2:00:00.500"`) {
		t.Errorf("DIDL is missing the res duration\n%s", didl)
	}

	// The media URI must be present.
	if !strings.Contains(didl, opts.URI) {
		t.Errorf("DIDL is missing the media URI\n%s", didl)
	}
}

// TestBuildDIDLWithSubtitle checks the subtitle res element.
func TestBuildDIDLWithSubtitle(t *testing.T) {
	subURL := "http://192.168.1.10:8080/m/tok/sub"
	didl := BuildDIDL(DIDLOptions{
		Title:       "Movie",
		URI:         "http://192.168.1.10:8080/m/tok/res",
		ContentType: "video/mp4",
		SubtitleURI: subURL,
	})

	if !strings.Contains(didl, `<res protocolInfo="http-get:*:text/srt:*">`) {
		t.Errorf("DIDL is missing the subtitle res element\n%s", didl)
	}
	if !strings.Contains(didl, subURL) {
		t.Errorf("DIDL is missing the subtitle URI\n%s", didl)
	}
	// The sec namespace must NOT be present unless Samsung was asked for.
	if strings.Contains(didl, "sec:CaptionInfoEx") {
		t.Errorf("DIDL has a CaptionInfoEx element without the Samsung flag\n%s", didl)
	}
}

// TestBuildDIDLSamsung checks Samsung's non-standard extension.
func TestBuildDIDLSamsung(t *testing.T) {
	subURL := "http://192.168.1.10:8080/m/tok/sub"
	didl := BuildDIDL(DIDLOptions{
		Title:       "Movie",
		URI:         "http://192.168.1.10:8080/m/tok/res",
		ContentType: "video/mp4",
		SubtitleURI: subURL,
		Samsung:     true,
	})

	// The sec namespace must be declared on the root element, or the
	// CaptionInfoEx element is meaningless.
	if !strings.Contains(didl, `xmlns:sec="http://www.sec.co.kr/"`) {
		t.Errorf("DIDL is missing the sec namespace declaration\n%s", didl)
	}
	if !strings.Contains(didl, `<sec:CaptionInfoEx`) {
		t.Errorf("DIDL is missing the CaptionInfoEx element\n%s", didl)
	}
	if !strings.Contains(didl, `sec:type="srt"`) {
		t.Errorf("CaptionInfoEx is missing its type\n%s", didl)
	}
	if !strings.Contains(didl, `protocolInfo="http-get:*:application/x-srt:*"`) {
		t.Errorf("CaptionInfoEx is missing its protocolInfo\n%s", didl)
	}
}

// TestDefaultProtocolInfo checks the DLNA flags.
//
// The operation flag must describe what the server actually does. Claiming
// a seek capability that is not implemented makes the TV's progress bar
// behave worse, not better.
func TestDefaultProtocolInfo(t *testing.T) {
	seekable := DefaultProtocolInfo("video/mp4", true)
	if !strings.Contains(seekable, "DLNA.ORG_OP=01") {
		t.Errorf("seekable protocolInfo should declare byte-range seek: %s", seekable)
	}
	if !strings.Contains(seekable, didlFileFlags) {
		t.Errorf("seekable protocolInfo should use the file flags: %s", seekable)
	}
	if strings.Contains(seekable, "DLNA.ORG_PN") {
		t.Errorf("protocolInfo should not claim a DLNA profile: %s", seekable)
	}

	live := DefaultProtocolInfo("video/mp2t", false)
	if !strings.Contains(live, "DLNA.ORG_OP=00") {
		t.Errorf("live protocolInfo should declare no seek: %s", live)
	}
	if !strings.Contains(live, didlLiveFlags) {
		t.Errorf("live protocolInfo should use the live flags: %s", live)
	}
}

// TestFormatDuration checks the UPnP time format.
func TestFormatDuration(t *testing.T) {
	tests := map[float64]string{
		0:       "0:00:00.000",
		1.5:     "0:00:01.500",
		60:      "0:01:00.000",
		3661.25: "1:01:01.250",
		7200.5:  "2:00:00.500",
	}
	for seconds, want := range tests {
		if got := formatDuration(seconds); got != want {
			t.Errorf("formatDuration(%v) = %q, want %q", seconds, got, want)
		}
	}
}

// TestEscapeXML checks the escaping used for the SOAP body.
//
// The DIDL-Lite metadata is embedded as a string value, so it must be
// escaped. Getting it wrong produces a renderer that silently ignores the
// metadata.
func TestEscapeXML(t *testing.T) {
	got := escapeXML(`<a href="x">Tom & Jerry's</a>`)
	for _, want := range []string{"&lt;", "&gt;", "&amp;", "&quot;", "&apos;"} {
		if !strings.Contains(got, want) {
			t.Errorf("escapeXML did not produce %s: %s", want, got)
		}
	}
	// The numeric character references Go produces by default are valid
	// XML, but Samsung's parser rejects them: a real Q80 answered
	// "402 Invalid Args" for metadata escaped that way. The named
	// entities must be used instead.
	for _, unwanted := range []string{"&#34;", "&#39;"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("escapeXML produced %s, which Samsung rejects: %s", unwanted, got)
		}
	}
	// The escaped form must not contain a raw angle bracket.
	if strings.Contains(got, "<a href") {
		t.Errorf("escapeXML left a raw tag: %s", got)
	}
}

// TestSOAPEnvelope checks the envelope shape.
//
// The SOAPAction header and the element namespace both have to match the
// service type or the renderer rejects the call.
func TestSOAPEnvelope(t *testing.T) {
	body := soapEnvelope("Play", avTransport, "<InstanceID>0</InstanceID>")
	if !strings.Contains(body, `xmlns:u="`+avTransport+`"`) {
		t.Errorf("envelope has the wrong namespace:\n%s", body)
	}
	if !strings.Contains(body, "<u:Play") {
		t.Errorf("envelope has the wrong action element:\n%s", body)
	}
	if !strings.Contains(body, "<InstanceID>0</InstanceID>") {
		t.Errorf("envelope is missing the arguments:\n%s", body)
	}
}

// TestParseSOAPFault checks the error code is extracted.
//
// The 705 in particular drives the Stop-and-retry logic, so misreading it
// would break casting entirely.
func TestParseSOAPFault(t *testing.T) {
	fault := `<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <s:Fault>
      <faultcode>s:Client</faultcode>
      <faultstring>UPnPError</faultstring>
      <detail>
        <UPnPError xmlns="urn:schemas-upnp-org:control-1-0">
          <errorCode>705</errorCode>
          <errorDescription>Transport is locked</errorDescription>
        </UPnPError>
      </detail>
    </s:Fault>
  </s:Body>
</s:Envelope>`

	err := parseSOAPFault([]byte(fault), "SetAVTransportURI")
	if !IsTransportLocked(err) {
		t.Fatalf("parseSOAPFault did not recognise the 705: %v", err)
	}
	if !strings.Contains(err.Error(), "705") {
		t.Errorf("error message does not include the code: %v", err)
	}
}
