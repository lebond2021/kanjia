package runtime

import (
	"encoding/json"
	"testing"
)

func TestSmartReportReadsATADisks(t *testing.T) {
	raw := []byte(`{
      "smart_status": {"passed": false},
      "temperature": {"current": 41},
      "power_on_time": {"hours": 21133},
      "ata_smart_attributes": {"table": [
        {"id": 1, "raw": {"value": 0}},
        {"id": 5, "raw": {"value": 8}},
        {"id": 197, "raw": {"value": 2}}
      ]}
    }`)
	var rep smartReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	health, temp, realloc, pending, hours := rep.values()
	if health != "failing" {
		t.Fatalf("health = %q, want failing", health)
	}
	if temp != 41 || realloc != 8 || pending != 2 || hours != 21133 {
		t.Fatalf("got temp=%d realloc=%d pending=%d hours=%d", temp, realloc, pending, hours)
	}
}

func TestSmartReportReadsNVMe(t *testing.T) {
	raw := []byte(`{
      "smart_status": {"passed": true},
      "nvme_smart_health_information_log": {"temperature": 37, "media_errors": 3, "percentage_used": 4}
    }`)
	var rep smartReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	health, temp, realloc, _, _ := rep.values()
	if health != "passed" {
		t.Fatalf("health = %q", health)
	}
	if temp != 37 {
		t.Fatalf("temp = %d", temp)
	}
	// NVMe has no reallocated-sector attribute; media errors land in the same
	// column because they mean the same thing to whoever reads the page.
	if realloc != 3 {
		t.Fatalf("realloc = %d", realloc)
	}
}

func TestSmartReportWithoutStatusIsUnknown(t *testing.T) {
	var rep smartReport
	if err := json.Unmarshal([]byte(`{"device": {"name": "/dev/sda"}}`), &rep); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	health, temp, _, _, _ := rep.values()
	if health != "unknown" {
		t.Fatalf("health = %q, want unknown", health)
	}
	if temp != 0 {
		t.Fatalf("temp = %d", temp)
	}
}

func TestSmartReportKeepsTheErrorMessage(t *testing.T) {
	raw := []byte(`{
      "smartctl": {"messages": [
        {"string": "Smartctl open device: /dev/sda failed: Operation not permitted", "severity": "error"}
      ], "exit_status": 2}
    }`)
	var rep smartReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := rep.firstError(); got != "Smartctl open device: /dev/sda failed: Operation not permitted" {
		t.Fatalf("firstError = %q", got)
	}
	// A warning is not a failure: only severity=error counts.
	var warn smartReport
	if err := json.Unmarshal([]byte(`{"smartctl": {"messages": [{"string": "x", "severity": "information"}]}}`), &warn); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := warn.firstError(); got != "" {
		t.Fatalf("information message treated as error: %q", got)
	}
}
