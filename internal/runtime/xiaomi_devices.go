package runtime

import (
	"context"
)

// XiaomiDevice is one device on the signed-in Xiaomi account, annotated with
// whether this install already manages it. The picker greys out the ones that
// are already here instead of letting a second copy in.
type XiaomiDevice struct {
	Did      string `json:"did"`
	Name     string `json:"name"`
	Model    string `json:"model"`
	Home     string `json:"home"`
	Room     string `json:"room"`
	Online   bool   `json:"online"`
	Camera   bool   `json:"camera"`
	Added    bool   `json:"added"`
	CameraID string `json:"camera_id,omitempty"`
}

// XiaomiDevices lists what the account can see. It borrows the PTZ session:
// both need the same passToken-derived credential, and building a second one
// costs another round of account hops.
func (r *Runtime) XiaomiDevices(ctx context.Context) ([]XiaomiDevice, error) {
	s, err := r.ptzSession(ctx)
	if err != nil {
		return nil, err
	}
	devices, err := s.HomeDevices(ctx)
	if err != nil {
		return nil, err
	}
	cams, err := r.st.ListCameras(ctx)
	if err != nil {
		return nil, err
	}
	byDID := make(map[string]string, len(cams))
	for _, c := range cams {
		if c.DID != "" {
			byDID[c.DID] = c.ID
		}
	}
	out := make([]XiaomiDevice, 0, len(devices))
	for _, d := range devices {
		item := XiaomiDevice{
			Did:    d.DID,
			Name:   d.Name,
			Model:  d.Model,
			Home:   d.Home,
			Room:   d.Room,
			Online: d.Online,
			Camera: d.Camera,
		}
		if id, ok := byDID[d.DID]; ok {
			item.Added = true
			item.CameraID = id
		}
		out = append(out, item)
	}
	return out, nil
}
