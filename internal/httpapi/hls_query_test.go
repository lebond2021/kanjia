package httpapi

import (
	"net/http/httptest"
	"testing"
)

func TestHLSProfileFromQuery(t *testing.T) {
	cases := []struct {
		query   string
		codec   string
		height  int
		wantErr bool
	}{
		{"", "", 0, false},
		{"?codec=copy", "", 0, false},
		{"?codec=h264", "h264", 720, false},
		{"?codec=H264&height=1080", "h264", 1080, false},
		{"?codec=h264&height=99", "", 0, true},
		{"?codec=h264&height=2161", "", 0, true},
		{"?codec=hevc", "", 0, true},
		{"?codec=h264&height=abc", "h264", 720, false},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/hls/x/index.m3u8"+c.query, nil)
		p, err := hlsProfileFromQuery(r)
		if c.wantErr {
			if err == nil {
				t.Errorf("%q: want error, got %+v", c.query, p)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: unexpected error %v", c.query, err)
			continue
		}
		if p.Codec != c.codec || p.Height != c.height {
			t.Errorf("%q: got %+v, want codec=%q height=%d", c.query, p, c.codec, c.height)
		}
	}
}
