// Package rtspserver exposes kanjia lenses as RTSP streams (RTP over TCP
// interleaved only). It is deliberately small: one video track, no audio, no
// UDP transport, no ONVIF discovery. That covers ffmpeg, Frigate, Home
// Assistant "generic camera" and VLC, which is what this daemon needs.
package rtspserver

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"kanjia/internal/media"
)

// Stream is one live lens handed to a client. The owner (runtime) closes it
// when the client goes away.
type Stream struct {
	Codec  media.Codec
	Params [][]byte
	Frames <-chan media.Frame
	Close  func()
}

// OpenFunc resolves a lens id to a live stream. It may block briefly while the
// first keyframe (and therefore the parameter sets) arrives.
type OpenFunc func(lens string) (*Stream, error)

// Options configures the listener.
type Options struct {
	Addr     string
	Username string
	Password string
	Logger   *slog.Logger
	Open     OpenFunc
}

// Server is a minimal RTSP listener.
type Server struct {
	opt Options
	log *slog.Logger
	ln  net.Listener
	wg  sync.WaitGroup
}

// New creates a server (not yet listening).
func New(opt Options) *Server {
	log := opt.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Server{opt: opt, log: log}
}

// Start binds the address and serves connections until Close.
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.opt.Addr)
	if err != nil {
		return err
	}
	s.ln = ln
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				s.serve(conn)
			}()
		}
	}()
	s.log.Info("rtsp listening", "addr", ln.Addr().String())
	return nil
}

// Close stops the listener and waits for active connections.
func (s *Server) Close() error {
	var err error
	if s.ln != nil {
		err = s.ln.Close()
	}
	s.wg.Wait()
	return err
}

type request struct {
	method  string
	url     string
	version string
	header  map[string]string
	body    []byte
}

func (r *request) get(k string) string { return r.header[strings.ToLower(k)] }

func readRequest(br *bufio.Reader) (*request, error) {
	line, err := br.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	parts := strings.SplitN(line, " ", 3)
	if len(parts) < 3 {
		return nil, fmt.Errorf("rtspserver: bad request line %q", line)
	}
	req := &request{method: parts[0], url: parts[1], version: parts[2], header: map[string]string{}}
	for {
		line, err = br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, ":"); ok {
			req.header[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	if n, _ := strconv.Atoi(req.get("Content-Length")); n > 0 && n < 1<<20 {
		req.body = make([]byte, n)
		if _, err := io.ReadFull(br, req.body); err != nil {
			return nil, err
		}
	}
	return req, nil
}

// lensFromPath accepts /lens/<camera>/<channel> and /lens/<percent-encoded id>.
func lensFromPath(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	path := strings.Trim(u.Path, "/")
	rest, ok := strings.CutPrefix(path, "lens/")
	if !ok {
		return "", errors.New("rtspserver: unknown path")
	}
	// Clients append the control suffix (trackID=0, streamid=0) to the base
	// URL from the SDP, so drop trailing non-numeric segments first.
	segs := strings.Split(rest, "/")
	for len(segs) > 1 {
		if _, err := strconv.Atoi(segs[len(segs)-1]); err == nil {
			break
		}
		segs = segs[:len(segs)-1]
	}
	rest = strings.Join(segs, "/")
	if i := strings.LastIndex(rest, "/"); i > 0 {
		cam, ch := rest[:i], rest[i+1:]
		if _, err := strconv.Atoi(ch); err == nil {
			return cam + "#" + ch, nil
		}
	}
	id, err := url.PathUnescape(rest)
	if err != nil {
		return "", err
	}
	return id, nil
}

func (s *Server) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Time{})
	br := bufio.NewReaderSize(conn, 16*1024)
	bw := bufio.NewWriterSize(conn, 16*1024)
	mu := &sync.Mutex{}

	writeResp := func(req *request, status string, hdr map[string]string) error {
		mu.Lock()
		defer mu.Unlock()
		var b strings.Builder
		fmt.Fprintf(&b, "RTSP/1.0 %s\r\n", status)
		if cseq := req.get("CSeq"); cseq != "" {
			fmt.Fprintf(&b, "CSeq: %s\r\n", cseq)
		}
		fmt.Fprintf(&b, "Server: kanjia\r\n")
		for k, v := range hdr {
			fmt.Fprintf(&b, "%s: %s\r\n", k, v)
		}
		b.WriteString("\r\n")
		if _, err := bw.WriteString(b.String()); err != nil {
			return err
		}
		return bw.Flush()
	}

	var (
		stream  *Stream
		session string
		playing bool
		stopCh  = make(chan struct{})
		once    sync.Once
	)
	defer func() {
		once.Do(func() { close(stopCh) })
		if stream != nil && stream.Close != nil {
			stream.Close()
		}
	}()

	for {
		req, err := readRequest(br)
		if err != nil {
			return
		}
		if s.opt.Username != "" && s.opt.Password != "" && !s.authOK(req) {
			_ = writeResp(req, "401 Unauthorized", map[string]string{
				"WWW-Authenticate": `Basic realm="kanjia"`,
			})
			continue
		}
		switch req.method {
		case "OPTIONS":
			_ = writeResp(req, "200 OK", map[string]string{
				"Public": "OPTIONS, DESCRIBE, SETUP, PLAY, TEARDOWN, GET_PARAMETER",
			})
		case "DESCRIBE":
			lens, err := lensFromPath(req.url)
			if err != nil {
				_ = writeResp(req, "404 Not Found", nil)
				continue
			}
			st, err := s.opt.Open(lens)
			if err != nil {
				s.log.Warn("rtsp open failed", "lens", lens, "err", err)
				_ = writeResp(req, "404 Not Found", nil)
				continue
			}
			stream = st
			sdp := buildSDP(st)
			_ = writeResp(req, "200 OK", map[string]string{
				"Content-Type":   "application/sdp",
				"Content-Base":   req.url + "/",
				"Content-Length": strconv.Itoa(len(sdp)),
			})
			mu.Lock()
			_, _ = bw.WriteString(sdp)
			_ = bw.Flush()
			mu.Unlock()
		case "SETUP":
			if stream == nil {
				_ = writeResp(req, "454 Session Not Found", nil)
				continue
			}
			if !strings.HasPrefix(strings.ToUpper(req.get("Transport")), "RTP/AVP/TCP") {
				_ = writeResp(req, "461 Unsupported Transport", nil)
				continue
			}
			if session == "" {
				session = randHex(8)
			}
			_ = writeResp(req, "200 OK", map[string]string{
				"Transport": "RTP/AVP/TCP;unicast;interleaved=0-1",
				"Session":   session + ";timeout=60",
			})
		case "PLAY":
			if stream == nil {
				_ = writeResp(req, "454 Session Not Found", nil)
				continue
			}
			_ = writeResp(req, "200 OK", map[string]string{
				"Session":  session,
				"RTP-Info": fmt.Sprintf("url=%s;seq=0;rtptime=0", req.url),
			})
			if !playing {
				playing = true
				go s.pump(conn, mu, stream, stopCh)
			}
		case "GET_PARAMETER", "SET_PARAMETER":
			_ = writeResp(req, "200 OK", nil)
		case "TEARDOWN":
			_ = writeResp(req, "200 OK", nil)
			return
		default:
			_ = writeResp(req, "405 Method Not Allowed", nil)
		}
	}
}

func (s *Server) authOK(req *request) bool {
	h := req.get("Authorization")
	if !strings.HasPrefix(h, "Basic ") {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(h[6:]))
	if err != nil {
		return false
	}
	user, pass, ok := strings.Cut(string(raw), ":")
	return ok && user == s.opt.Username && pass == s.opt.Password
}

func buildSDP(st *Stream) string {
	var b strings.Builder
	b.WriteString("v=0\r\n")
	b.WriteString("o=- 0 0 IN IP4 0.0.0.0\r\n")
	b.WriteString("s=kanjia\r\n")
	b.WriteString("c=IN IP4 0.0.0.0\r\n")
	b.WriteString("t=0 0\r\n")
	b.WriteString("a=control:*\r\n")
	b.WriteString("m=video 0 RTP/AVP 96\r\n")
	b.WriteString("a=control:trackID=0\r\n")
	switch st.Codec {
	case media.CodecH265:
		b.WriteString("a=rtpmap:96 H265/90000\r\n")
		b.WriteString("a=fmtp:96 " + fmtpH265(st.Params) + "\r\n")
	default:
		b.WriteString("a=rtpmap:96 H264/90000\r\n")
		b.WriteString("a=fmtp:96 " + fmtpH264(st.Params) + "\r\n")
	}
	return b.String()
}

func fmtp(spName string, params [][]byte) string {
	var vals []string
	for _, p := range params {
		if len(p) > 0 {
			vals = append(vals, base64.StdEncoding.EncodeToString(p))
		}
	}
	return spName + "=" + strings.Join(vals, ",")
}

func fmtpH265(params [][]byte) string {
	var vps, sps, pps string
	for _, p := range params {
		if len(p) < 2 {
			continue
		}
		switch (p[0] >> 1) & 0x3f {
		case 32:
			vps = base64.StdEncoding.EncodeToString(p)
		case 33:
			sps = base64.StdEncoding.EncodeToString(p)
		case 34:
			pps = base64.StdEncoding.EncodeToString(p)
		}
	}
	out := "packetization-mode=1"
	if vps != "" {
		out += ";sprop-vps=" + vps
	}
	if sps != "" {
		out += ";sprop-sps=" + sps
	}
	if pps != "" {
		out += ";sprop-pps=" + pps
	}
	return out
}

func fmtpH264(params [][]byte) string {
	var sps, pps string
	for _, p := range params {
		if len(p) == 0 {
			continue
		}
		switch p[0] & 0x1f {
		case 7:
			sps = base64.StdEncoding.EncodeToString(p)
		case 8:
			pps = base64.StdEncoding.EncodeToString(p)
		}
	}
	return "packetization-mode=1;sprop-parameter-sets=" + sps + "," + pps
}

// pump writes interleaved RTP until the client disappears.
func (s *Server) pump(conn net.Conn, mu *sync.Mutex, st *Stream, stop <-chan struct{}) {
	const mtu = 1200
	var seq uint16
	var lastTS uint32
	ssrc := binary.BigEndian.Uint32([]byte{0x6b, 0x6a, 0x00, 0x01})

	send := func(payload []byte, ts uint32, marker bool) error {
		pkt := make([]byte, 12+len(payload))
		pkt[0] = 0x80
		pkt[1] = 96
		if marker {
			pkt[1] |= 0x80
		}
		binary.BigEndian.PutUint16(pkt[2:], seq)
		binary.BigEndian.PutUint32(pkt[4:], ts)
		binary.BigEndian.PutUint32(pkt[8:], ssrc)
		copy(pkt[12:], payload)
		seq++
		frame := make([]byte, 4+len(pkt))
		frame[0] = '$'
		frame[1] = 0
		binary.BigEndian.PutUint16(frame[2:], uint16(len(pkt)))
		copy(frame[4:], pkt)
		mu.Lock()
		defer mu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, err := conn.Write(frame)
		return err
	}

	sendFrame := func(f media.Frame) error {
		ts := uint32(f.PTS * 90 / 1000)
		// Arrival-time PTS can repeat or go backwards when the library delivers a
		// burst; keep RTP timestamps strictly increasing without inflating the
		// timeline (a forced minimum step would make clients run ahead).
		if ts <= lastTS {
			ts = lastTS + 1
		}
		lastTS = ts
		nals := splitAnnexB(f.Data)
		if len(nals) == 0 {
			return nil
		}
		// Refresh parameter sets ahead of every keyframe: some clients ignore
		// sprop-* from the SDP and only decode after in-band VPS/SPS/PPS.
		if f.Keyframe && len(st.Params) > 0 {
			nals = append(append([][]byte{}, st.Params...), nals...)
		}
		for i, nal := range nals {
			last := i == len(nals)-1
			if err := sendNAL(send, nal, ts, last && true, st.Codec, mtu); err != nil {
				return err
			}
		}
		return nil
	}

	for {
		select {
		case <-stop:
			return
		case f, ok := <-st.Frames:
			if !ok {
				return
			}
			if err := sendFrame(f); err != nil {
				return
			}
		}
	}
}

func sendNAL(send func([]byte, uint32, bool) error, nal []byte, ts uint32, marker bool, codec media.Codec, mtu int) error {
	if len(nal) == 0 {
		return nil
	}
	if len(nal) <= mtu {
		return send(nal, ts, marker)
	}
	switch codec {
	case media.CodecH265:
		hdr0, hdr1 := nal[0], nal[1]
		nalType := (hdr0 >> 1) & 0x3f
		body := nal[2:]
		first := true
		for len(body) > 0 {
			n := mtu - 3
			if n > len(body) {
				n = len(body)
			}
			chunk := body[:n]
			body = body[n:]
			fu := make([]byte, 3+len(chunk))
			fu[0] = (hdr0 & 0x81) | (49 << 1)
			fu[1] = hdr1
			fu[2] = nalType
			if first {
				fu[2] |= 0x80
				first = false
			}
			if len(body) == 0 {
				fu[2] |= 0x40
			}
			copy(fu[3:], chunk)
			if err := send(fu, ts, marker && len(body) == 0); err != nil {
				return err
			}
		}
		return nil
	default:
		nalType := nal[0] & 0x1f
		nri := nal[0] & 0x60
		body := nal[1:]
		first := true
		for len(body) > 0 {
			n := mtu - 2
			if n > len(body) {
				n = len(body)
			}
			chunk := body[:n]
			body = body[n:]
			fu := make([]byte, 2+len(chunk))
			fu[0] = nri | 28
			fu[1] = nalType
			if first {
				fu[1] |= 0x80
				first = false
			}
			if len(body) == 0 {
				fu[1] |= 0x40
			}
			copy(fu[2:], chunk)
			if err := send(fu, ts, marker && len(body) == 0); err != nil {
				return err
			}
		}
		return nil
	}
}

// splitAnnexB returns the NAL units of an Annex-B access unit without start
// codes. Length-prefixed input is returned as a single unit.
func splitAnnexB(data []byte) [][]byte {
	var out [][]byte
	i := 0
	start := -1
	for i+3 <= len(data) {
		if data[i] == 0 && data[i+1] == 0 && data[i+2] == 1 {
			if start >= 0 {
				out = append(out, trimTrailingZeros(data[start:i]))
			}
			i += 3
			start = i
			continue
		}
		i++
	}
	if start >= 0 {
		out = append(out, trimTrailingZeros(data[start:]))
	}
	if len(out) == 0 && len(data) > 0 {
		out = append(out, data)
	}
	return out
}

func trimTrailingZeros(b []byte) []byte {
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	return b
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x", b)
}
