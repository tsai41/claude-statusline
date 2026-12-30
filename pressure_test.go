package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPressureNullAndExpired(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"session_id": "a", "transcript_path": path, "context_window": map[string]any{"remaining_percentage": nil}, "rate_limits": map[string]any{"five_hour": map[string]any{"used_percentage": 99, "resets_at": 1}}})
	p, ok := makePressure(raw, time.Now())
	if !ok || p.ContextRemaining != nil || p.FiveHour != nil || p.SevenDay != nil {
		t.Fatalf("unknown fields became known: %+v", p)
	}
}

func TestPressureValidIndependentAndPrivate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	raw, _ := json.Marshal(map[string]any{"session_id": "a", "prompt_id": "p1", "transcript_path": path, "secret": "not recorded", "context_window": map[string]any{"remaining_percentage": 29.0}, "rate_limits": map[string]any{"five_hour": map[string]any{"used_percentage": 81.0, "resets_at": now.Add(time.Hour).Unix()}}})
	p, ok := makePressure(raw, now)
	if !ok || p.ContextRemaining == nil || *p.ContextRemaining != 29 || p.FiveHour == nil || p.FiveHour.RemainingPercentage != 19 || p.SevenDay != nil {
		t.Fatalf("unexpected snapshot: %+v", p)
	}
	old := currentFlags
	defer func() { currentFlags = old }()
	currentFlags.usageDir = filepath.Join(dir, "usage")
	writeSessionPressure(raw)
	f := filepath.Join(currentFlags.usageDir+".sessions", p.SourceKey+".json")
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if json.Unmarshal(b, &stored) != nil || stored["secret"] != nil || stored["transcript_path"] != nil {
		t.Fatal("unneeded data recorded")
	}
	info, err := os.Stat(f)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("unsafe mode", err)
	}
	k, _ := pressureKey("b", path)
	if k == p.SourceKey {
		t.Fatal("sessions mixed")
	}
}
