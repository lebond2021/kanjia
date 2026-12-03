// Package evsearch turns a short natural-language phrase into the filters the
// event list already understands.
//
// The point is not to guess intent from a full sentence: it is to let someone
// type "车 昨天 有切片" or "奶奶 门口" instead of clicking five controls. Words
// it recognises become filters; everything else is left as text and matched
// against lens, person and rule names, which is what the free-text search did
// before.
package evsearch

import (
	"strings"
	"time"
)

// Query is the result of parsing one phrase.
type Query struct {
	// Types narrows event types ("person", "vehicle", "pet", "motion",
	// "face", "line", "dwell"). Empty means "no type filter".
	Types []string
	// FromMS and ToMS are an inclusive window in unix milliseconds. Zero means
	// unbounded on that side.
	FromMS int64
	ToMS   int64
	// HasClip is set when the phrase asks for events with (or without) a clip.
	HasClip *bool
	// Text is what is left after the vocabulary is removed. It is matched the
	// same way the plain `q` parameter always was: lens name, person name, or
	// rule name.
	Text string
	// Chips are short human-readable labels for the filters that were applied,
	// so the UI can show what the sentence was understood as.
	Chips []string
}

// keyword is one phrase fragment and what it means.
type keyword struct {
	word string
	kind string // "type", "day", "clock", "clip"
	arg  string
}

// keywords are checked longest-first so "人脸" wins over "人".
var keywords = []keyword{
	{"没有切片", "clip", "no"},
	{"有切片", "clip", "yes"},
	{"有录像", "clip", "yes"},
	{"人脸", "type", "face"},
	{"宠物", "type", "pet"},
	{"陌生人", "type", "face"},
	{"行人", "type", "person"},
	{"有人", "type", "person"},
	{"人", "type", "person"},
	{"汽车", "type", "vehicle"},
	{"车辆", "type", "vehicle"},
	{"开车", "type", "vehicle"},
	{"车", "type", "vehicle"},
	{"猫", "type", "pet"},
	{"狗", "type", "pet"},
	{"宠物", "type", "pet"},
	{"越线", "type", "line"},
	{"穿过", "type", "line"},
	{"停留", "type", "dwell"},
	{"逗留", "type", "dwell"},
	{"动静", "type", "motion"},
	{"运动", "type", "motion"},
	{"今天", "day", "0"},
	{"昨天", "day", "-1"},
	{"前天", "day", "-2"},
	{"上午", "clock", "morning"},
	{"早上", "clock", "morning"},
	{"中午", "clock", "noon"},
	{"下午", "clock", "afternoon"},
	{"傍晚", "clock", "evening"},
	{"晚上", "clock", "night"},
	{"夜里", "clock", "late"},
	{"凌晨", "clock", "late"},
}

// clockWindows are half-open hour ranges inside one day.
var clockWindows = map[string][2]int{
	"morning":   {6, 12},
	"noon":      {11, 14},
	"afternoon": {12, 18},
	"evening":   {17, 20},
	"night":     {18, 24},
	"late":      {0, 6},
}

var typeLabels = map[string]string{
	"person":  "人",
	"vehicle": "车",
	"pet":     "宠物",
	"motion":  "运动",
	"line":    "越线",
	"dwell":   "停留",
	"face":    "人脸",
}

// Parse reads a phrase. now fixes the day boundaries so "昨天" is stable for
// one request.
func Parse(phrase string, now time.Time) Query {
	var out Query
	rest := strings.TrimSpace(phrase)
	if rest == "" {
		return out
	}

	seenType := map[string]bool{}
	var dayOff *int
	var clock string

	// Match longest keywords first regardless of their order in the table, so
	// removing "人脸" cannot leave a stray "人".
	for _, kw := range orderedByLength(keywords) {
		if !strings.Contains(rest, kw.word) {
			continue
		}
		rest = strings.ReplaceAll(rest, kw.word, " ")
		switch kw.kind {
		case "type":
			if !seenType[kw.arg] {
				seenType[kw.arg] = true
				out.Types = append(out.Types, kw.arg)
			}
		case "clip":
			b := kw.arg != "no"
			out.HasClip = &b
		case "day":
			off := 0
			switch kw.arg {
			case "-1":
				off = -1
			case "-2":
				off = -2
			}
			dayOff = &off
		case "clock":
			clock = kw.arg
		}
	}

	out.Text = strings.Join(strings.Fields(rest), " ")

	// A day word defines the window; a clock word narrows it inside that day
	// (today by default).
	if dayOff != nil || clock != "" {
		off := 0
		if dayOff != nil {
			off = *dayOff
		}
		base := startOfDay(now).AddDate(0, 0, off)
		from := base
		to := base.Add(24 * time.Hour)
		if clock != "" {
			if w, ok := clockWindows[clock]; ok {
				from = base.Add(time.Duration(w[0]) * time.Hour)
				to = base.Add(time.Duration(w[1]) * time.Hour)
			}
		}
		if off == 0 && now.Before(to) {
			to = now
		}
		out.FromMS = from.UnixMilli()
		out.ToMS = to.UnixMilli()
	}

	for _, t := range out.Types {
		out.Chips = append(out.Chips, typeLabels[t])
	}
	if dayOff != nil || clock != "" {
		label := ""
		if dayOff != nil {
			switch *dayOff {
			case 0:
				label = "今天"
			case -1:
				label = "昨天"
			case -2:
				label = "前天"
			}
		}
		if clock != "" {
			for w, win := range clockWindows {
				if w == clock {
					label += hourLabel(win)
				}
			}
		}
		out.Chips = append(out.Chips, label)
	}
	if out.HasClip != nil {
		if *out.HasClip {
			out.Chips = append(out.Chips, "有切片")
		} else {
			out.Chips = append(out.Chips, "无切片")
		}
	}
	return out
}

func hourLabel(w [2]int) string {
	switch w[0] {
	case 0:
		return "夜里"
	case 6:
		return "上午"
	case 11:
		return "中午"
	case 12:
		return "下午"
	case 17:
		return "傍晚"
	case 18:
		return "晚上"
	}
	return ""
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// orderedByLength sorts copy of the table longest-first.
func orderedByLength(in []keyword) []keyword {
	out := make([]keyword, len(in))
	copy(out, in)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && len(out[j].word) > len(out[j-1].word); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
