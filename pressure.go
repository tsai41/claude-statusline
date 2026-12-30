package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"time"
)

// Session pressure is independent from the account-level usage snapshot. Only
// metadata is written, never transcript content, credentials or other payloads.
type pressureInput struct {
	SessionID      string `json:"session_id"`
	PromptID       string `json:"prompt_id"`
	TranscriptPath string `json:"transcript_path"`
	ContextWindow  *struct {
		RemainingPercentage *float64 `json:"remaining_percentage"`
		UsedPercentage      *float64 `json:"used_percentage"`
	} `json:"context_window"`
	RateLimits *struct {
		FiveHour *pressureRawWindow `json:"five_hour"`
		SevenDay *pressureRawWindow `json:"seven_day"`
	} `json:"rate_limits"`
}

type pressureRawWindow struct {
	UsedPercentage *float64    `json:"used_percentage"`
	ResetsAt       interface{} `json:"resets_at"`
}

type pressureWindow struct {
	RemainingPercentage float64 `json:"remaining_percentage"`
	ResetsAt            string  `json:"resets_at"`
}

type sessionPressure struct {
	Version          int             `json:"version"`
	SessionID        string          `json:"session_id"`
	SourceKey        string          `json:"source_key"`
	PromptID         string          `json:"prompt_id,omitempty"`
	ObservedAt       string          `json:"observed_at"`
	ContextRemaining *float64        `json:"context_remaining,omitempty"`
	FiveHour         *pressureWindow `json:"five_hour,omitempty"`
	SevenDay         *pressureWindow `json:"seven_day,omitempty"`
}

func validPercent(p *float64) bool {
	return p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0) && *p >= 0 && *p <= 100
}

func pressureKey(session, source string) (string, bool) {
	if session == "" || len(session) > 128 || source == "" || !filepath.IsAbs(source) {
		return "", false
	}
	real, err := filepath.EvalSymlinks(source)
	if err != nil {
		return "", false
	}
	info, err := os.Stat(real)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	sum := sha256.Sum256([]byte(session + "\x00" + filepath.Clean(real)))
	return hex.EncodeToString(sum[:]), true
}

func pressureQuota(w *pressureRawWindow, now time.Time) *pressureWindow {
	if w == nil || !validPercent(w.UsedPercentage) {
		return nil
	}
	reset, ok := normalizeResetsAt(w.ResetsAt)
	if !ok {
		return nil
	}
	t, err := time.Parse(time.RFC3339, reset)
	if err != nil || !t.After(now) {
		return nil
	}
	return &pressureWindow{100 - *w.UsedPercentage, reset}
}

func makePressure(raw []byte, now time.Time) (sessionPressure, bool) {
	var x pressureInput
	if json.Unmarshal(raw, &x) != nil {
		return sessionPressure{}, false
	}
	key, ok := pressureKey(x.SessionID, x.TranscriptPath)
	if !ok {
		return sessionPressure{}, false
	}
	p := sessionPressure{Version: 1, SessionID: x.SessionID, SourceKey: key, PromptID: x.PromptID, ObservedAt: now.UTC().Format(time.RFC3339)}
	if x.ContextWindow != nil {
		if validPercent(x.ContextWindow.RemainingPercentage) {
			p.ContextRemaining = x.ContextWindow.RemainingPercentage
		} else if validPercent(x.ContextWindow.UsedPercentage) {
			remaining := 100 - *x.ContextWindow.UsedPercentage
			p.ContextRemaining = &remaining
		}
	}
	if x.RateLimits != nil {
		p.FiveHour = pressureQuota(x.RateLimits.FiveHour, now)
		p.SevenDay = pressureQuota(x.RateLimits.SevenDay, now)
	}
	return p, true
}

// Keep pressure in a separate sibling dir so the account snapshot reader and
// existing uninstall handling are unaffected. An unknown observation supersedes
// a prior observation; null never becomes 0.
func writeSessionPressure(raw []byte) {
	dir := usageDir()
	if dir == "" {
		return
	}
	now := time.Now()
	p, ok := makePressure(raw, now)
	if !ok {
		return
	}
	dir += ".sessions"
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	path := filepath.Join(dir, p.SourceKey+".json")
	if old, err := os.ReadFile(path); err == nil {
		var prev sessionPressure
		if json.Unmarshal(old, &prev) == nil {
			t, _ := time.Parse(time.RFC3339, prev.ObservedAt)
			prev.ObservedAt = p.ObservedAt
			a, _ := json.Marshal(prev)
			b, _ := json.Marshal(p)
			if string(a) == string(b) && !t.After(now) && now.Sub(t) < time.Minute {
				return
			}
		}
	}
	if b, err := json.Marshal(p); err == nil {
		writeFileAtomic(dir, path, b)
	}
}
