package httpapi

import (
	"encoding/json"
	"testing"
)

func decodeDetect(t *testing.T, settings string) map[string]map[string]any {
	t.Helper()
	if settings == "" {
		return nil
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(settings), &root); err != nil {
		t.Fatalf("settings is not JSON: %v (%s)", err, settings)
	}
	raw, ok := root["detect"]
	if !ok {
		return nil
	}
	var detect map[string]any
	if err := json.Unmarshal(raw, &detect); err != nil {
		t.Fatalf("detect is not an object: %v", err)
	}
	return map[string]map[string]any{"detect": detect}
}

func TestMergeCameraDetectionSetsKeys(t *testing.T) {
	var p cameraDetectionPayload
	if err := json.Unmarshal([]byte(`{"motion":false,"ai":true}`), &p); err != nil {
		t.Fatal(err)
	}
	got := mergeCameraDetection("", &p)
	detect := decodeDetect(t, got)["detect"]
	if detect["motion"] != false || detect["ai"] != true {
		t.Fatalf("unexpected detect block: %v", detect)
	}
}

func TestMergeCameraDetectionKeepsOtherKeys(t *testing.T) {
	var p cameraDetectionPayload
	if err := json.Unmarshal([]byte(`{"motion":false}`), &p); err != nil {
		t.Fatal(err)
	}
	got := mergeCameraDetection(`{"detect":{"ai":true},"note":"门口"}`, &p)
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(got), &root); err != nil {
		t.Fatal(err)
	}
	if _, ok := root["note"]; !ok {
		t.Fatalf("unknown keys must survive: %s", got)
	}
	detect := decodeDetect(t, got)["detect"]
	if detect["ai"] != true {
		t.Fatalf("existing ai flag lost: %v", detect)
	}
	if detect["motion"] != false {
		t.Fatalf("motion not written: %v", detect)
	}
}

func TestMergeCameraDetectionNullClears(t *testing.T) {
	var p cameraDetectionPayload
	if err := json.Unmarshal([]byte(`{"motion":null}`), &p); err != nil {
		t.Fatal(err)
	}
	if !p.Motion.Set || p.Motion.Value != nil {
		t.Fatalf("null must be recorded as an explicit clear: %+v", p.Motion)
	}
	got := mergeCameraDetection(`{"detect":{"motion":true,"ai":false}}`, &p)
	detect := decodeDetect(t, got)["detect"]
	if _, ok := detect["motion"]; ok {
		t.Fatalf("motion override should be gone: %v", detect)
	}
	if detect["ai"] != false {
		t.Fatalf("ai must be untouched: %v", detect)
	}
	// Clearing the last key drops the whole detect object.
	var all cameraDetectionPayload
	_ = json.Unmarshal([]byte(`{"ai":null}`), &all)
	got = mergeCameraDetection(got, &all)
	if decodeDetect(t, got) != nil {
		t.Fatalf("empty detect should be removed: %s", got)
	}
}

func TestMergeCameraDetectionAbsentLeavesAlone(t *testing.T) {
	var p cameraDetectionPayload
	if err := json.Unmarshal([]byte(`{}`), &p); err != nil {
		t.Fatal(err)
	}
	in := `{"detect":{"motion":true}}`
	if got := mergeCameraDetection(in, &p); got != in {
		t.Fatalf("absent payload must not rewrite settings: %s", got)
	}
}
