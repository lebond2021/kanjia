package onvif

import "testing"

const sampleProbeMatch = `<?xml version="1.0" encoding="UTF-8"?>
<e:Envelope xmlns:e="http://www.w3.org/2003/05/soap-envelope"
            xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery"
            xmlns:a="http://schemas.xmlsoap.org/ws/2004/08/addressing">
  <e:Body>
    <d:ProbeMatches>
      <d:ProbeMatch>
        <a:EndpointReference><a:Address>urn:uuid:1111</a:Address></a:EndpointReference>
        <d:Types>dn:NetworkVideoTransmitter</d:Types>
        <d:Scopes>onvif://www.onvif.org/type/video_encoder onvif://www.onvif.org/name/Driveway%20Cam onvif://www.onvif.org/hardware/IPC-HFW onvif://www.onvif.org/location/garage</d:Scopes>
        <d:XAddrs>http://192.168.1.64/onvif/device_service http://[fe80::1]/onvif/device_service</d:XAddrs>
      </d:ProbeMatch>
    </d:ProbeMatches>
  </e:Body>
</e:Envelope>`

func TestParseProbeMatchReadsScopes(t *testing.T) {
	devices := parseProbeMatch([]byte(sampleProbeMatch))
	if len(devices) != 2 {
		t.Fatalf("got %d devices, want 2 (one IPv4 and one IPv6 address)", len(devices))
	}
	d := devices[0]
	if d.XAddr != "http://192.168.1.64/onvif/device_service" {
		t.Fatalf("xaddr = %q", d.XAddr)
	}
	if d.Name != "Driveway%20Cam" {
		t.Fatalf("name = %q, want the raw scope value", d.Name)
	}
	if d.Hardware != "IPC-HFW" {
		t.Fatalf("hardware = %q", d.Hardware)
	}
	if d.Location != "garage" {
		t.Fatalf("location = %q", d.Location)
	}
}

func TestParseProbeMatchIgnoresGarbage(t *testing.T) {
	if got := parseProbeMatch([]byte("<not-xml")); got != nil {
		t.Fatalf("got %v, want nil", got)
	}
	if got := parseProbeMatch([]byte(`<e:Envelope xmlns:e="x"><e:Body/></e:Envelope>`)); len(got) != 0 {
		t.Fatalf("got %v, want no devices", got)
	}
}

func TestScopeValueHandlesTrailingSlash(t *testing.T) {
	cases := map[string]string{
		"onvif://www.onvif.org/name/Driveway":  "Driveway",
		"onvif://www.onvif.org/name/Driveway/": "Driveway",
		"plain":                                "plain",
		"":                                     "",
	}
	for in, want := range cases {
		if got := scopeValue(in); got != want {
			t.Fatalf("scopeValue(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestXMLEscape(t *testing.T) {
	if got := xmlEscape(`a<b&c`); got != "a&lt;b&amp;c" {
		t.Fatalf("got %q", got)
	}
}
