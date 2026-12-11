//go:build teststall

package recorder

// A fault injector for the record-gap acceptance test. It is compiled only with
// `-tags teststall`, and the release build (docker/Dockerfile) does not pass
// that tag, so the shipped daemon cannot be told to stop recording.
//
// KANJIA_TEST_REC_STALL=<after_seconds>:<duration_seconds>
// KANJIA_TEST_REC_STALL_LENS=<substring>      (optional, default every lens)
// KANJIA_TEST_REC_STALL_MODE=video|all        (default video: audio keeps writing)

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

func init() {
	spec := strings.TrimSpace(os.Getenv("KANJIA_TEST_REC_STALL"))
	if spec == "" {
		return
	}
	parts := strings.SplitN(spec, ":", 2)
	if len(parts) != 2 {
		return
	}
	after, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	dur, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || after < 0 || dur <= 0 {
		return
	}
	want := strings.TrimSpace(os.Getenv("KANJIA_TEST_REC_STALL_LENS"))
	audioToo := strings.EqualFold(os.Getenv("KANJIA_TEST_REC_STALL_MODE"), "all")

	var mu sync.Mutex
	var start time.Time
	stallHook = func(lens string, audio bool) bool {
		if want != "" && !strings.Contains(lens, want) {
			return false
		}
		if audio && !audioToo {
			return false
		}
		mu.Lock()
		if start.IsZero() {
			start = time.Now()
		}
		elapsed := time.Since(start)
		mu.Unlock()
		return elapsed >= time.Duration(after)*time.Second &&
			elapsed < time.Duration(after+dur)*time.Second
	}
}
