// Package mqttbridge publishes kanjia state and events to an MQTT broker and
// registers Home Assistant discovery entities.
package mqttbridge

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
)

// Options configures the bridge.
type Options struct {
	Broker   string
	ClientID string
	Username string
	Password string
	Prefix   string
	Logger   *slog.Logger
}

// Bridge is a thin publisher around a paho client.
type Bridge struct {
	opt Options
	log *slog.Logger
	c   paho.Client

	mu     sync.RWMutex
	online bool
}

// New creates a bridge; call Start to connect.
func New(opt Options) *Bridge {
	if opt.Prefix == "" {
		opt.Prefix = "kanjia"
	}
	if opt.ClientID == "" {
		opt.ClientID = "kanjia"
	}
	log := opt.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Bridge{opt: opt, log: log.With("mod", "mqtt")}
}

// Start connects to the broker and publishes the online availability.
func (b *Bridge) Start() error {
	o := paho.NewClientOptions().
		AddBroker(b.opt.Broker).
		SetClientID(b.opt.ClientID).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(10*time.Second).
		SetKeepAlive(30*time.Second).
		SetWill(b.topic("status"), "offline", 1, true).
		SetOnConnectHandler(func(paho.Client) {
			b.mu.Lock()
			b.online = true
			b.mu.Unlock()
			b.Publish("status", []byte("online"), true)
			b.log.Info("mqtt connected", "broker", b.opt.Broker)
		}).
		SetConnectionLostHandler(func(_ paho.Client, err error) {
			b.mu.Lock()
			b.online = false
			b.mu.Unlock()
			b.log.Warn("mqtt connection lost", "err", err)
		})
	if b.opt.Username != "" {
		o.SetUsername(b.opt.Username)
	}
	if b.opt.Password != "" {
		o.SetPassword(b.opt.Password)
	}
	b.c = paho.NewClient(o)
	tok := b.c.Connect()
	if !tok.WaitTimeout(10 * time.Second) {
		return fmt.Errorf("mqtt: connect timeout")
	}
	return tok.Error()
}

// Close disconnects and marks the bridge offline.
func (b *Bridge) Close() {
	if b.c == nil {
		return
	}
	b.Publish("status", []byte("offline"), true)
	b.c.Disconnect(300)
}

// Online reports whether the client currently has a connection.
func (b *Bridge) Online() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.online
}

func (b *Bridge) topic(parts ...string) string {
	return b.opt.Prefix + "/" + strings.Join(parts, "/")
}

// Publish sends a payload; failures are logged, never returned, because the
// bridge must not stall recording or detection.
func (b *Bridge) Publish(suffix string, payload []byte, retain bool) {
	if b.c == nil {
		return
	}
	tok := b.c.Publish(b.topic(suffix), 0, retain, payload)
	go func() {
		if !tok.WaitTimeout(5 * time.Second) {
			b.log.Debug("mqtt publish timeout", "topic", suffix)
			return
		}
		if err := tok.Error(); err != nil {
			b.log.Debug("mqtt publish failed", "topic", suffix, "err", err)
		}
	}()
}

// Camera is the discovery metadata for one camera.
type Camera struct {
	ID       string
	Name     string
	Model    string
	Channels int
}

// Discover registers Home Assistant entities for one camera.
func (b *Bridge) Discover(c Camera) {
	if c.Name == "" {
		c.Name = c.ID
	}
	device := map[string]any{
		"identifiers":  []string{"kanjia_" + c.ID},
		"name":         c.Name,
		"manufacturer": "Xiaomi",
		"model":        c.Model,
		"sw_version":   "kanjia",
	}
	avail := map[string]any{
		"availability_topic":       b.topic("status"),
		"payload_available":        "online",
		"payload_not_available":    "offline",
		"json_attributes_topic":    b.topic("camera", c.ID, "event"),
		"json_attributes_template": "{{ value_json.attrs | tojson }}",
	}
	// camera snapshot entity
	cam := map[string]any{
		"name":           c.Name,
		"unique_id":      "kanjia_" + c.ID + "_camera",
		"topic":          b.topic("camera", c.ID, "snapshot"),
		"image_encoding": "b64",
		"device":         device,
	}
	merge(cam, avail)
	b.publishJSON("homeassistant/camera/kanjia_"+c.ID+"/config", cam, true)

	// one binary_sensor per detection type
	for _, t := range []string{"motion", "person", "vehicle", "pet"} {
		bs := map[string]any{
			"name":        c.Name + " " + typeLabel(t),
			"unique_id":   "kanjia_" + c.ID + "_" + t,
			"state_topic": b.topic("camera", c.ID, t),
			"payload_on":  "ON",
			"payload_off": "OFF",
			"off_delay":   15,
			"device":      device,
			"icon":        typeIcon(t),
		}
		merge(bs, avail)
		b.publishJSON("homeassistant/binary_sensor/kanjia_"+c.ID+"_"+t+"/config", bs, true)
	}
}

func typeLabel(t string) string {
	switch t {
	case "motion":
		return "移动"
	case "person":
		return "有人"
	case "vehicle":
		return "车辆"
	case "pet":
		return "宠物"
	}
	return t
}

func typeIcon(t string) string {
	switch t {
	case "motion":
		return "mdi:motion-sensor"
	case "person":
		return "mdi:account"
	case "vehicle":
		return "mdi:car"
	case "pet":
		return "mdi:paw"
	}
	return "mdi:eye"
}

func merge(dst, src map[string]any) {
	for k, v := range src {
		if _, ok := dst[k]; !ok {
			dst[k] = v
		}
	}
}

func (b *Bridge) publishJSON(topic string, v any, retain bool) {
	buf, err := json.Marshal(v)
	if err != nil {
		return
	}
	if b.c == nil {
		return
	}
	tok := b.c.Publish(topic, 0, retain, buf)
	go func() { _ = tok.WaitTimeout(5 * time.Second) }()
}

// Event describes one detection to publish.
type Event struct {
	ID        int64   `json:"id"`
	Lens      string  `json:"lens"`
	Camera    string  `json:"camera"`
	Type      string  `json:"type"`
	Score     float64 `json:"score"`
	HasPerson bool    `json:"has_person"`
	StartMS   int64   `json:"start_ms"`
	EndMS     int64   `json:"end_ms"`
	ThumbPath string  `json:"-"`
}

// PublishEvent sends the event JSON, flips the matching binary_sensor on, and
// publishes the snapshot (base64 JPEG) when one is available.
func (b *Bridge) PublishEvent(ev Event, snapshot []byte) {
	payload, err := json.Marshal(map[string]any{
		"id":         ev.ID,
		"lens":       ev.Lens,
		"type":       ev.Type,
		"score":      ev.Score,
		"has_person": ev.HasPerson,
		"start_ms":   ev.StartMS,
		"end_ms":     ev.EndMS,
		"attrs": map[string]any{
			"event_id": ev.ID,
			"score":    ev.Score,
			"start":    time.UnixMilli(ev.StartMS).Format(time.RFC3339),
		},
	})
	if err == nil {
		b.Publish("camera/"+ev.Camera+"/event", payload, false)
	}
	kind := ev.Type
	if kind == "" || kind == "object" {
		kind = "motion"
	}
	b.Publish("camera/"+ev.Camera+"/"+kind, []byte("ON"), false)
	if len(snapshot) > 0 {
		enc := base64.StdEncoding.EncodeToString(snapshot)
		b.Publish("camera/"+ev.Camera+"/snapshot", []byte(enc), true)
	}
}

// PublishLenses announces the lens count for one camera (diagnostics topic).
func (b *Bridge) PublishLenses(camID string, lenses int) {
	b.Publish("camera/"+camID+"/lenses", []byte(fmt.Sprintf("%d", lenses)), true)
}
