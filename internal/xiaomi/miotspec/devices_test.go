package miotspec

import "testing"

const deviceListJSON = `{
  "code": 0,
  "message": "ok",
  "result": {
    "list": [
      {"did":"111","name":"客厅摄像头","model":"mijia.camera.v3","isOnline":true,
       "home_id":"h1","home_name":"家","room_id":"r1","room_name":"客厅"},
      {"did":"222","name":"门口","model":"chuangmi.camera.ipc019","isOnline":1,
       "home_name":"家","room_name":"门厅"},
      {"did":"333","name":"台灯","model":"yeelink.light.lamp1","isOnline":true,
       "home_name":"家","room_name":"书房"},
      {"did":"444","name":"虚拟组","model":"mijia.camera.v3","isOnline":true,"isVirtual":true},
      {"did":"","name":"缺 did","model":"mijia.camera.v3","isOnline":true}
    ]
  }
}`

func TestParseDeviceListKeepsCameras(t *testing.T) {
	devices, err := parseDeviceList([]byte(deviceListJSON))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(devices) != 3 {
		t.Fatalf("got %d devices, want 3 (virtual and did-less dropped): %+v", len(devices), devices)
	}
	if devices[0].DID != "111" || !devices[0].Camera || devices[0].Room != "客厅" {
		t.Fatalf("first row = %+v", devices[0])
	}
	// isOnline as 1 is still online; the lamp is not a camera but stays in the
	// list so the picker can say "this is not a camera" if it wants to.
	if !devices[1].Online || !devices[1].Camera {
		t.Fatalf("second row = %+v, want online camera", devices[1])
	}
	if devices[2].Camera {
		t.Fatalf("lamp flagged as a camera: %+v", devices[2])
	}
}

func TestParseDeviceListReportsAnError(t *testing.T) {
	if _, err := parseDeviceList([]byte(`{"code":401,"message":"auth"}`)); err == nil {
		t.Fatal("code 401 should be an error")
	} else if err.Error() != "auth" {
		t.Fatalf("err = %q, want the cloud message", err.Error())
	}
	if _, err := parseDeviceList([]byte(`not json`)); err == nil {
		t.Fatal("garbage should be an error")
	}
}

func TestTruthy(t *testing.T) {
	for _, s := range []string{"true", "1", `"true"`, `"1"`} {
		if !truthy([]byte(s)) {
			t.Fatalf("%s should be online", s)
		}
	}
	for _, s := range []string{"false", "0", `""`, "null"} {
		if truthy([]byte(s)) {
			t.Fatalf("%s should be offline", s)
		}
	}
}
