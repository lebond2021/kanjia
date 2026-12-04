package miotspec

import (
	"context"
	"encoding/json"
	"strings"
)

// Device is one row of the account's device list. The cloud returns every
// device in every home as one flat array; Room and Home are the names the app
// shows, which is what a person recognises when picking cameras.
type Device struct {
	DID    string `json:"did"`
	Name   string `json:"name"`
	Model  string `json:"model"`
	Online bool   `json:"online"`
	Home   string `json:"home"`
	Room   string `json:"room"`
	// Camera is a hint from the model string, not from the cloud: the list has
	// no "kind" field, and a camera model always carries the word.
	Camera bool `json:"camera"`
}

// rawDevice is the wire shape. isOnline arrives as true on newer homes and as
// 1 on older ones, so it is decoded loosely.
type rawDevice struct {
	DID       string          `json:"did"`
	Name      string          `json:"name"`
	Model     string          `json:"model"`
	IsOnline  json.RawMessage `json:"isOnline"`
	HomeName  string          `json:"home_name"`
	RoomName  string          `json:"room_name"`
	ParentID  string          `json:"parent_id"`
	IsVirtual bool            `json:"isVirtual"`
}

// HomeDevices lists every device the account can see.
func (s *Session) HomeDevices(ctx context.Context) ([]Device, error) {
	raw, err := s.Post(ctx, "/home/device_list", map[string]any{
		"getVirtualModel": false,
		"getHuamiDevices": 0,
	})
	if err != nil {
		return nil, err
	}
	return parseDeviceList(raw)
}

func parseDeviceList(raw []byte) ([]Device, error) {
	var out struct {
		Code    int         `json:"code"`
		Message string      `json:"message"`
		Result  struct {
			List []rawDevice `json:"list"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out.Code != 0 {
		return nil, &listError{code: out.Code, msg: out.Message}
	}
	devices := make([]Device, 0, len(out.Result.List))
	for _, d := range out.Result.List {
		if d.DID == "" || d.IsVirtual {
			continue
		}
		devices = append(devices, Device{
			DID:    d.DID,
			Name:   d.Name,
			Model:  d.Model,
			Online: truthy(d.IsOnline),
			Home:   d.HomeName,
			Room:   d.RoomName,
			Camera: isCameraModel(d.Model),
		})
	}
	return devices, nil
}

type listError struct {
	code int
	msg  string
}

func (e *listError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return "miotspec: device list failed"
}

// isCameraModel keeps the picker to things that can actually stream. Xiaomi
// names cameras mijia.camera.v3, chuangmi.camera.ipc019, island.camera.ipc009
// and so on; the word camera is the only reliable part.
func isCameraModel(model string) bool {
	return strings.Contains(strings.ToLower(model), "camera")
}

// truthy accepts true, 1 and "1", which is what isOnline has looked like across
// firmware versions.
func truthy(raw json.RawMessage) bool {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	return s == "true" || s == "1"
}
