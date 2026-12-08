// Vendored from github.com/AlexxIT/go2rtc (MIT) at e220416fd477324be6d4e85491b1b2903a8bf4ee
// plus the CamDeck engine patch (MIT, github.com/lovemelong1/CamDeck).
// Only the client layer is kept: no go2rtc core, no producers.
package miss

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"sync"
	"time"

	"kanjia/internal/xiaomi/proto/tutk"
	"kanjia/internal/xiaomi/proto/crypto"
	"kanjia/internal/xiaomi/proto/miss/cs2"
)

const (
	codecH264 = 4
	codecH265 = 5
	codecPCM  = 1024
	codecPCMU = 1026
	codecPCMA = 1027
	codecOPUS = 1032
)

type Conn interface {
	Protocol() string
	Version() string
	ReadCommand() (cmd uint32, data []byte, err error)
	WriteCommand(cmd uint32, data []byte) error
	ReadPacket() (hdr, payload []byte, err error)
	WritePacket(hdr, payload []byte) error
	RemoteAddr() net.Addr
	SetDeadline(t time.Time) error
	Close() error
}

func NewClient(rawURL string) (*Client, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}

	// 1. Check if we can create shared key.
	query := u.Query()
	key, err := crypto.CalcSharedKey(query.Get("device_public"), query.Get("client_private"))
	if err != nil {
		return nil, err
	}

	model := query.Get("model")

	// 2. Check if this vendor supported.
	var conn Conn
	switch s := query.Get("vendor"); s {
	case "cs2":
		conn, err = cs2.DialOptions(cs2.Options{
			Host:       u.Host,
			Transport:  query.Get("transport"),
			UID:        query.Get("uid"),
			InitString: query.Get("init_string"),
			CRCKey:     query.Get("crc_key"),
		})
	case "tutk":
		conn, err = tutk.Dial(u.Host, query.Get("uid"), "Miss", "client")
	default:
		err = fmt.Errorf("miss: unsupported vendor %s", s)
	}

	if err != nil {
		return nil, err
	}

	err = login(conn, query.Get("client_public"), query.Get("sign"))
	if err != nil {
		_ = conn.Close()
		return nil, err
	}

	return &Client{Conn: conn, key: key, model: model, subdid: query.Get("subdid")}, nil
}

type Client struct {
	Conn
	key    []byte
	model  string
	subdid string // camera DID behind a hub (mxiang.camera.mwc10)
	rdtMu  sync.Mutex
}

const (
	cmdAuthReq           = 0x100
	cmdAuthRes           = 0x101
	cmdVideoStart        = 0x102
	cmdVideoStop         = 0x103
	cmdAudioStart        = 0x104
	cmdAudioStop         = 0x105
	cmdSpeakerStartReq   = 0x106
	cmdSpeakerStartRes   = 0x107
	cmdSpeakerStop       = 0x108
	cmdStreamCtrlReq     = 0x109
	cmdStreamCtrlRes     = 0x10A
	cmdGetAudioFormatReq = 0x10B
	cmdGetAudioFormatRes = 0x10C
	cmdPlaybackReq       = 0x10D
	cmdPlaybackRes       = 0x10E
	cmdPlaybackSetSpeed  = 0x10F
	cmdDevInfoReq        = 0x110
	cmdDevInfoRes        = 0x111
	cmdMotorReq          = 0x112
	cmdMotorRes          = 0x113
	cmdEncoded           = 0x1001
)

func login(conn Conn, clientPublic, sign string) error {
	s := fmt.Sprintf(`{"public_key":"%s","sign":"%s","uuid":"","support_encrypt":0}`, clientPublic, sign)
	if err := conn.WriteCommand(cmdAuthReq, []byte(s)); err != nil {
		return err
	}

	_, data, err := conn.ReadCommand()
	if err != nil {
		return err
	}

	if !bytes.Contains(data, []byte(`"result":"success"`)) {
		return fmt.Errorf("miss: auth: %s", data)
	}

	return nil
}

func (c *Client) Version() string {
	return fmt.Sprintf("%s (%s)", c.Conn.Version(), c.model)
}

func (c *Client) WriteCommand(data []byte) error {
	data, err := crypto.Encode(data, c.key)
	if err != nil {
		return err
	}
	return c.Conn.WriteCommand(cmdEncoded, data)
}

const (
	ModelDafang  = "isa.camera.df3"
	ModelLoockV2 = "loock.cateye.v02"
	ModelC200    = "chuangmi.camera.046c04"
	ModelC300    = "chuangmi.camera.72ac1"
	ModelC300v2  = "xiaomi.camera.c01a01"
	// ModelYunluP50 is a smart door with a peephole camera.
	// It reports media timestamps in microseconds instead of milliseconds.
	ModelYunluP50 = "yunlu.door.sd2106"
	// ModelXiaofang looks like it has the same firmware as the ModelDafang.
	// There is also an older model "isa.camera.isc5" that only works with the legacy protocol.
	ModelXiaofang = "isa.camera.isc5c1"
)

func (c *Client) StartMedia(channel, quality, audio string) error {
	if audio == "" {
		audio = "1"
	}

	// Battery cameras behind a hub: the hub selects the camera by its DID.
	if c.subdid != "" {
		data := binary.BigEndian.AppendUint32(nil, cmdVideoStart)
		data = fmt.Appendf(data, `{"enableaudio":%s,"subdid":"%s"}`, audio, c.subdid)
		return c.WriteCommand(data)
	}

	switch c.model {
	case ModelDafang, ModelXiaofang:
		var q, a byte
		if quality == "sd" {
			q = 1 // 0 - hd, 1 - sd, default - hd
		}
		if audio != "0" {
			a = 1 // 0 - off, 1 - on, default - on
		}

		return errors.Join(
			c.WriteCommand(dafangVideoQuality(q)),
			c.WriteCommand(dafangVideoStart(1, a)),
		)
	}

	// 0 - auto, 1 - sd, 2 - hd, default - hd
	switch quality {
	case "", "hd":
		// Some models have broken codec settings in quality 3.
		// Some models have low quality in quality 2.
		// Different models require different default quality settings.
		switch c.model {
		case ModelC200, ModelC300, ModelC300v2:
			quality = "3"
		default:
			quality = "2"
		}
	case "sd":
		quality = "1"
	case "auto":
		quality = "0"
	}

	data := binary.BigEndian.AppendUint32(nil, cmdVideoStart)
	switch channel {
	case "", "0":
		data = fmt.Appendf(data, `{"videoquality":%s,"enableaudio":%s}`, quality, audio)
	default:
		data = fmt.Appendf(data, `{"videoquality":-1,"videoquality2":%s,"enableaudio":%s}`, quality, audio)
	}
	return c.WriteCommand(data)
}

type RDTConn interface {
	ReadRDT() ([]byte, error)
	WriteRDT(data []byte) error
}

type RDTTimeoutConn interface {
	ReadRDTTimeout(timeout time.Duration) ([]byte, error)
}

type RDTDrainConn interface {
	DrainRDT() int
}

type SDRecordSegment struct {
	Start    uint32 `json:"start"`
	Duration uint32 `json:"duration"`
	Type     uint8  `json:"type"` // 0=normal, 1=motion, 2=alarm/person
}

func (c *Client) WriteRDT(data []byte) error {
	rdt, ok := c.Conn.(RDTConn)
	if !ok {
		return fmt.Errorf("miss: RDT not supported on %s", c.Conn.Protocol())
	}
	enc, err := crypto.Encode(data, c.key)
	if err != nil {
		return err
	}
	return rdt.WriteRDT(enc)
}

func (c *Client) ReadRDT() ([]byte, error) {
	rdt, ok := c.Conn.(RDTConn)
	if !ok {
		return nil, fmt.Errorf("miss: RDT not supported on %s", c.Conn.Protocol())
	}
	raw, err := rdt.ReadRDT()
	if err != nil {
		return nil, err
	}
	return crypto.Decode(raw, c.key)
}

func (c *Client) ReadRDTTimeout(timeout time.Duration) ([]byte, error) {
	if rdt, ok := c.Conn.(RDTTimeoutConn); ok {
		raw, err := rdt.ReadRDTTimeout(timeout)
		if err != nil {
			return nil, err
		}
		return crypto.Decode(raw, c.key)
	}
	return c.ReadRDT()
}

// sdStorageChannel maps a go2rtc stream channel parameter (e.g. "2" for a dual-lens
// camera's fixed lens) to Xiaomi's MISS SD recording storage channel ID (0 = main/PTZ,
// 10 = secondary/fixed lens on CW500/C500/C300/Cam4 dual-lens models).
func sdStorageChannel(channel string) uint32 {
	switch channel {
	case "", "0", "1":
		return 0
	case "2", "10":
		return 10
	default:
		if n, err := strconv.Atoi(channel); err == nil && n > 0 {
			return uint32(n)
		}
		return 0
	}
}

func buildSDTimelineRequest(storageCh uint32, totalLen int) []byte {
	if storageCh == 0 {
		req := make([]byte, 4)
		binary.LittleEndian.PutUint32(req, 6) // RDT_CMD_GET_TIMELINE = 6
		return req
	}
	if totalLen < 24 {
		totalLen = 24
	}
	req := make([]byte, totalLen)
	binary.LittleEndian.PutUint32(req[0:4], 6)         // RDT_CMD_GET_TIMELINE = 6
	binary.LittleEndian.PutUint32(req[4:8], 0)         // declared length word = 0 (official SDK form)
	binary.LittleEndian.PutUint32(req[16:20], storageCh) // storage channel at payload[8..11]
	return req
}

func prefers24ByteSDIndex(model string) bool {
	switch model {
	case "xiaomi.camera.082ac1", "xiaomi.camera.082ae2", "xiaomi.camera.odc302", "xiaomi.camera.odg301":
		return true
	}
	return false
}

// GetSDTimeline requests the camera's MicroSD recording index over CS2 RDT (Channel 1).
// Safe to call even while Channel 2 is actively streaming live video (never mutates socket deadlines).
func (c *Client) GetSDTimeline(channel ...string) ([]SDRecordSegment, error) {
	ch := uint32(0)
	if len(channel) > 0 {
		ch = sdStorageChannel(channel[0])
	}
	if ch == 0 {
		return c.getSDTimelineWithReq(buildSDTimelineRequest(0, 4))
	}
	primaryLen, fallbackLen := 32, 24
	if prefers24ByteSDIndex(c.model) {
		primaryLen, fallbackLen = 24, 32
	}
	segs, err := c.getSDTimelineWithReq(buildSDTimelineRequest(ch, primaryLen))
	if err == nil && len(segs) > 0 {
		return segs, nil
	}
	altSegs, altErr := c.getSDTimelineWithReq(buildSDTimelineRequest(ch, fallbackLen))
	if altErr == nil && (len(altSegs) > 0 || err != nil) {
		return altSegs, nil
	}
	return segs, err
}

func (c *Client) getSDTimelineWithReq(req []byte) ([]SDRecordSegment, error) {
	c.rdtMu.Lock()
	defer c.rdtMu.Unlock()

	// Discard any leftover RDT chunks from a previously timed-out timeline request.
	if drainer, ok := c.Conn.(RDTDrainConn); ok {
		drainer.DrainRDT()
	}

	if err := c.WriteRDT(req); err != nil {
		return nil, fmt.Errorf("miss: timeline send: %w", err)
	}

	var totalLen int
	var buf []byte
	gotHeader := false
	totalDeadline := time.Now().Add(20 * time.Second)

	for !gotHeader || len(buf) < totalLen {
		rem := time.Until(totalDeadline)
		if rem <= 0 {
			return nil, fmt.Errorf("miss: timeline overall timeout (%d/%d)", len(buf), totalLen)
		}
		if rem > 15*time.Second {
			rem = 15 * time.Second
		}
		chunk, err := c.ReadRDTTimeout(rem)
		if err != nil {
			return nil, fmt.Errorf("miss: timeline recv (%d/%d): %w", len(buf), totalLen, err)
		}
		if !gotHeader {
			if len(chunk) < 12 {
				continue
			}
			totalLen = int(binary.LittleEndian.Uint32(chunk[4:8]))
			gotHeader = true
			if totalLen == 0 {
				return nil, nil
			}
			if totalLen > 16*1024*1024 {
				return nil, fmt.Errorf("miss: timeline too large: %d", totalLen)
			}
			buf = make([]byte, 0, totalLen)
			if len(chunk) > 12 {
				buf = append(buf, chunk[12:]...)
			}
		} else {
			buf = append(buf, chunk...)
		}
	}

	if len(buf) > totalLen {
		buf = buf[:totalLen]
	}

	count := len(buf) / 8
	out := make([]SDRecordSegment, 0, count)
	for i := 0; i < count; i++ {
		e := buf[i*8 : i*8+8]
		if e[7] == 1 {
			continue // deleted / invalid record
		}
		start := binary.LittleEndian.Uint32(e[0:4])
		dur := uint32(e[4])
		if start < 1577836800 || start > 2524608000 {
			continue
		}
		if dur == 0 {
			if e[5] == 1 || e[6] == 1 {
				dur = 60
			} else {
				continue
			}
		}
		var typ uint8
		if e[6] == 1 {
			typ = 2
		} else if e[5] == 1 {
			typ = 1
		}
		out = append(out, SDRecordSegment{
			Start:    start,
			Duration: dur,
			Type:     typ,
		})
	}
	return out, nil
}

func (c *Client) StartPlayback(startTime, endTime, offset, speed int, channel ...string) error {
	if speed <= 0 {
		speed = 1
	}
	if offset < 0 {
		offset = 0
	}
	autoSwitch := 0
	if endTime <= 0 {
		endTime = 0
		autoSwitch = 1
	}
	storageCh := uint32(0)
	if len(channel) > 0 {
		storageCh = sdStorageChannel(channel[0])
	}
	data := binary.BigEndian.AppendUint32(nil, cmdPlaybackReq)
	if storageCh > 0 {
		// Dual-lens firmware (e.g. isa.camera.hlmax / CW500 Dual / C500 Dual / C300 Dual)
		// switches to its array parser when "channel" is present and requires all five of
		// starttime, endtime, offset, speed, and channel to be matching JSON integer arrays.
		data = fmt.Appendf(
			data,
			`{"sessionid":%d,"starttime":[%d],"endtime":[%d],"offset":[%d],"speed":[%d],"channel":[%d],"avchannelmerge":1,"autoswitchtolive":%d}`,
			startTime, startTime, endTime, offset, speed, storageCh, autoSwitch,
		)
	} else {
		data = fmt.Appendf(
			data,
			`{"sessionid":%d,"starttime":%d,"endtime":%d,"autoswitchtolive":%d,"offset":%d,"speed":%d}`,
			startTime, startTime, endTime, autoSwitch, offset, speed,
		)
	}
	return c.WriteCommand(data)
}

func (c *Client) SetPlaybackSpeed(sessionID, speed int) error {
	if speed <= 0 {
		speed = 1
	}
	data := binary.BigEndian.AppendUint32(nil, cmdPlaybackSetSpeed)
	data = fmt.Appendf(data, `{"sessionid":%d,"speed":%d}`, sessionID, speed)
	return c.WriteCommand(data)
}

const (
	motorLeft      = 1
	motorRight     = 2
	motorUp        = 3
	motorDown      = 4
	motorCalibrate = 5
	motorStop      = -1001
)

// MoveMotor sends a local PTZ motor command over the active encrypted MISS control channel.
// direction: left | right | up | down | stop | calibrate
func (c *Client) MoveMotor(direction string) error {
	switch c.model {
	case ModelDafang, ModelXiaofang:
		var h, v byte
		switch direction {
		case "left":
			h = 1
		case "right":
			h = 2
		case "up":
			v = 2
		case "down":
			v = 1
		case "stop":
			// h=0, v=0
		default:
			return fmt.Errorf("miss: invalid ptz direction %q", direction)
		}
		return c.WriteCommand(dafangRaw(0xff2404, h, v, 5))
	}

	var op int
	switch direction {
	case "left":
		op = motorLeft
	case "right":
		op = motorRight
	case "up":
		op = motorUp
	case "down":
		op = motorDown
	case "stop":
		op = motorStop
	case "calibrate":
		op = motorCalibrate
	default:
		return fmt.Errorf("miss: invalid ptz direction %q", direction)
	}
	data := binary.BigEndian.AppendUint32(nil, cmdMotorReq)
	data = fmt.Appendf(data, `{"operation":%d}`, op)
	return c.WriteCommand(data)
}

func (c *Client) StopMedia() error {
	data := binary.BigEndian.AppendUint32(nil, cmdVideoStop)
	if c.subdid != "" {
		data = fmt.Appendf(data, `{"videoquality":0,"enableaudio":0,"subdid":"%s"}`, c.subdid)
	}
	return c.WriteCommand(data)
}

func (c *Client) StartAudio() error {
	data := binary.BigEndian.AppendUint32(nil, cmdAudioStart)
	return c.WriteCommand(data)
}

func (c *Client) StartSpeaker() error {
	data := binary.BigEndian.AppendUint32(nil, cmdSpeakerStartReq)
	return c.WriteCommand(data)
}

// SpeakerCodec if the camera model has a non-standard two-way codec.
func (c *Client) SpeakerCodec() uint32 {
	switch c.model {
	case ModelDafang, ModelXiaofang, "isa.camera.hlc6":
		return codecPCM
	case "chuangmi.camera.72ac1":
		return codecOPUS
	}
	return 0
}

const hdrSize = 32

func (c *Client) ReadPacket() (*Packet, error) {
	hdr, payload, err := c.Conn.ReadPacket()
	if err != nil {
		return nil, fmt.Errorf("miss: read media: %w", err)
	}

	if len(hdr) < hdrSize {
		return nil, fmt.Errorf("miss: packet header too small")
	}

	payload, err = crypto.DecodeInPlace(payload, c.key)
	if err != nil {
		return nil, err
	}

	pkt := &Packet{
		CodecID:    binary.LittleEndian.Uint32(hdr[4:]),
		Sequence:   binary.LittleEndian.Uint32(hdr[8:]),
		Flags:      binary.LittleEndian.Uint32(hdr[12:]),
		TimestampS: binary.LittleEndian.Uint32(hdr[24:]),
		Payload:    payload,
	}

	switch c.model {
	case ModelDafang, ModelXiaofang, ModelLoockV2:
		// Dafang has ts in sec
		// LoockV2 has ts in msec for video, but zero ts for audio
		pkt.Timestamp = uint64(time.Now().UnixMilli())
	case ModelYunluP50:
		// YunluP50 has ts in usec
		pkt.Timestamp = binary.LittleEndian.Uint64(hdr[16:]) / 1000
	default:
		pkt.Timestamp = binary.LittleEndian.Uint64(hdr[16:])
	}

	return pkt, nil
}

func (c *Client) WriteAudio(codecID uint32, payload []byte) error {
	payload, err := crypto.Encode(payload, c.key) // new payload will have new size!
	if err != nil {
		return err
	}

	n := uint32(len(payload))

	header := make([]byte, hdrSize)
	binary.LittleEndian.PutUint32(header, n)
	binary.LittleEndian.PutUint32(header[4:], codecID)
	binary.LittleEndian.PutUint64(header[16:], uint64(time.Now().UnixMilli())) // not really necessary
	return c.Conn.WritePacket(header, payload)
}

type Packet struct {
	//Length    uint32
	CodecID    uint32
	Sequence   uint32
	Flags      uint32
	Timestamp  uint64 // msec
	TimestampS uint32 // unix sec (used during SD playback)
	//Reserved uint32
	Payload []byte
}

func (p *Packet) SampleRate() uint32 {
	// flag:         1 0011 000 - sample rate 16000
	// flag: 100 00 01 0000 000 - sample rate  8000
	v := (p.Flags >> 3) & 0b1111
	if v != 0 {
		return 16000
	}
	return 8000
}

//func (p *Packet) AudioUnknown1() byte {
//	return byte((p.Flags >> 7) & 0b11)
//}
//
//func (p *Packet) AudioUnknown2() byte {
//	return byte((p.Flags >> 9) & 0b11)
//}

func dafangRaw(cmd uint32, args ...byte) []byte {
	payload := tutk.ICAM(cmd, args...)

	data := make([]byte, 4+len(payload)*2)
	copy(data, "\x7f\xff\xff\xff")
	hex.Encode(data[4:], payload)
	return data
}

// DafangVideoQuality 0 - hd, 1 - sd
func dafangVideoQuality(quality uint8) []byte {
	return dafangRaw(0xff07d5, quality)
}

func dafangVideoStart(video, audio uint8) []byte {
	return dafangRaw(0xff07d8, video, audio)
}

//func dafangLeft() []byte {
//	return dafangRaw(0xff2404, 2, 0, 5)
//}
//
//func dafangRight() []byte {
//	return dafangRaw(0xff2404, 1, 0, 5)
//}
//
//func dafangUp() []byte {
//	return dafangRaw(0xff2404, 0, 2, 5)
//}
//
//func dafangDown() []byte {
//	return dafangRaw(0xff2404, 0, 1, 5)
//}
//
//func dafangStop() []byte {
//	return dafangRaw(0xff2404, 0, 0, 5)
//}
