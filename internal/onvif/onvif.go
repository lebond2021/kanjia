// Package onvif speaks just enough ONVIF to get a camera onto the wall: find
// devices on the LAN with WS-Discovery, then ask one for its RTSP URL. It is
// deliberately not a general ONVIF client — profiles, PTZ and events all have
// proper APIs we do not need yet.
package onvif

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Device is one ONVIF device found by WS-Discovery.
type Device struct {
	XAddr    string `json:"xaddr"`
	Name     string `json:"name"`
	Hardware string `json:"hardware"`
	Location string `json:"location"`
}

const multicastAddr = "239.255.255.250:3702"

const probeEnvelope = `<?xml version="1.0" encoding="UTF-8"?>
<e:Envelope xmlns:e="http://www.w3.org/2003/05/soap-envelope"
            xmlns:w="http://schemas.xmlsoap.org/ws/2004/08/addressing"
            xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery"
            xmlns:dn="http://www.onvif.org/ver10/network/wsdl">
  <e:Header>
    <w:MessageID>uuid:kanjia-probe</w:MessageID>
    <w:To e:mustUnderstand="true">urn:schemas-xmlsoap-org:ws:2005:04:discovery</w:To>
    <w:Action e:mustUnderstand="true">http://schemas.xmlsoap.org/ws/2005/04/discovery/Probe</w:Action>
  </e:Header>
  <e:Body>
    <d:Probe>
      <d:Types>dn:NetworkVideoTransmitter</d:Types>
    </d:Probe>
  </e:Body>
</e:Envelope>`

// Discover sends a WS-Discovery probe and collects answers until the timeout
// expires. A missing network interface is reported as an error; no devices is
// simply an empty slice.
func Discover(ctx context.Context, timeout time.Duration) ([]Device, error) {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return nil, fmt.Errorf("onvif: listen: %w", err)
	}
	defer conn.Close()

	dst, err := net.ResolveUDPAddr("udp4", multicastAddr)
	if err != nil {
		return nil, fmt.Errorf("onvif: resolve multicast: %w", err)
	}
	if _, err := conn.WriteToUDP([]byte(probeEnvelope), dst); err != nil {
		return nil, fmt.Errorf("onvif: send probe: %w", err)
	}

	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetReadDeadline(deadline)

	seen := make(map[string]bool)
	var out []Device
	buf := make([]byte, 64<<10)
	for {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return out, nil
			}
			if ctx.Err() != nil {
				return out, nil
			}
			return out, err
		}
		for _, d := range parseProbeMatch(buf[:n]) {
			if seen[d.XAddr] {
				continue
			}
			seen[d.XAddr] = true
			out = append(out, d)
		}
		if time.Now().After(deadline) {
			return out, nil
		}
	}
}

type probeMatchEnvelope struct {
	Body struct {
		Match struct {
			XAddrs string `xml:"XAddrs"`
			Scopes string `xml:"Scopes"`
		} `xml:"ProbeMatches>ProbeMatch"`
	} `xml:"Body"`
}

func parseProbeMatch(raw []byte) []Device {
	var env probeMatchEnvelope
	if err := xml.Unmarshal(raw, &env); err != nil {
		return nil
	}
	var out []Device
	for _, addr := range strings.Fields(env.Body.Match.XAddrs) {
		if !strings.HasPrefix(addr, "http") {
			continue
		}
		d := Device{XAddr: addr}
		for _, scope := range strings.Fields(env.Body.Match.Scopes) {
			switch {
			case strings.Contains(scope, "/name/"):
				d.Name = scopeValue(scope)
			case strings.Contains(scope, "/hardware/"):
				d.Hardware = scopeValue(scope)
			case strings.Contains(scope, "/location/"):
				d.Location = scopeValue(scope)
			}
		}
		out = append(out, d)
	}
	return out
}

// scopeValue turns a scope URI into its last path segment.
func scopeValue(scope string) string {
	scope = strings.TrimSuffix(scope, "/")
	if i := strings.LastIndexByte(scope, '/'); i >= 0 && i+1 < len(scope) {
		return scope[i+1:]
	}
	return scope
}

const profilesBody = `<?xml version="1.0" encoding="UTF-8"?>
<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope">
  <s:Body xmlns:trt="http://www.onvif.org/ver10/media/wsdl">
    <trt:GetProfiles/>
  </s:Body>
</s:Envelope>`

const streamBodyTemplate = `<?xml version="1.0" encoding="UTF-8"?>
<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope">
  <s:Body xmlns:trt="http://www.onvif.org/ver10/media/wsdl"
          xmlns:tt="http://www.onvif.org/ver10/schema">
    <trt:GetStreamUri>
      <trt:StreamSetup>
        <tt:Stream>RTP-Unicast</tt:Stream>
        <tt:Transport><tt:Protocol>RTSP</tt:Protocol></tt:Transport>
      </trt:StreamSetup>
      <trt:ProfileToken>%s</trt:ProfileToken>
    </trt:GetStreamUri>
  </s:Body>
</s:Envelope>`

type profilesReply struct {
	Body struct {
		Response struct {
			Profiles []struct {
				Token string `xml:"token,attr"`
				Name  string `xml:"Name"`
			} `xml:"Profiles"`
		} `xml:"GetProfilesResponse"`
	} `xml:"Body"`
}

type streamReply struct {
	Body struct {
		Response struct {
			MediaURI struct {
				URI string `xml:"Uri"`
			} `xml:"MediaUri"`
		} `xml:"GetStreamUriResponse"`
	} `xml:"Body"`
}

// StreamURI asks a device for the RTSP URL of its first media profile. The
// credentials are sent as HTTP Basic; cameras that only accept WS-Security
// UsernameToken answer 401 and the caller sees that message.
func StreamURI(ctx context.Context, xaddr, user, pass string) (string, error) {
	client := &http.Client{Timeout: 8 * time.Second}
	post := func(body string, out any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, xaddr, bytes.NewBufferString(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", `application/soap+xml; charset=utf-8`)
		if user != "" || pass != "" {
			req.SetBasicAuth(user, pass)
		}
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("onvif: %w", err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return fmt.Errorf("onvif: read: %w", err)
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return errors.New("onvif: device rejected the credentials")
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("onvif: device answered %d", resp.StatusCode)
		}
		if err := xml.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("onvif: parse: %w", err)
		}
		return nil
	}

	var profiles profilesReply
	if err := post(profilesBody, &profiles); err != nil {
		return "", err
	}
	list := profiles.Body.Response.Profiles
	if len(list) == 0 {
		return "", errors.New("onvif: device reports no media profiles")
	}
	token := list[0].Token
	if token == "" {
		return "", errors.New("onvif: profile has no token")
	}

	var stream streamReply
	if err := post(fmt.Sprintf(streamBodyTemplate, xmlEscape(token)), &stream); err != nil {
		return "", err
	}
	uri := strings.TrimSpace(stream.Body.Response.MediaURI.URI)
	if uri == "" {
		return "", errors.New("onvif: device returned an empty stream URI")
	}
	return uri, nil
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
