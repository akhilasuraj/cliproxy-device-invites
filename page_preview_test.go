package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestWritePreview renders the panel page with demo data when PREVIEW=1, for
// visual checks: dist/preview-light.html and dist/preview-dark.html.
//
//	PREVIEW=1 go test -run TestWritePreview
func TestWritePreview(t *testing.T) {
	if os.Getenv("PREVIEW") != "1" {
		t.Skip("PREVIEW not set")
	}
	stubAccounts(t, map[string]string{"auth-a": "alex@example.com", "auth-b": "sam.longer-address@example.com"})
	now := time.Now()
	st := pageFixture(now)
	// A device waiting for first use has made no requests, so it has no usage.
	delete(st.Usage, "dev_wait")
	// A few more days of usage, so the week differs from today.
	for i := 1; i < 5; i++ {
		day := now.AddDate(0, 0, -i).Local().Format(dayLayout)
		st.Usage["dev_active"][day] = &DayUsage{Requests: 30, Input: 300_000, Output: 120_000, ByAuth: map[string]int64{"auth-b": 20, "auth-a": 10}}
	}
	st.Devices = append(st.Devices, Device{ID: "dev_kitchen", Name: "Family desktop in the kitchen", Command: "bolt-home", Platform: "windows",
		CreatedAt: now.Add(-100 * time.Hour), FirstUsedAt: tp(now.Add(-99 * time.Hour)), LastUsedAt: tp(now.Add(-26 * time.Hour))})
	st.Usage["dev_kitchen"] = map[string]*DayUsage{now.AddDate(0, 0, -1).Local().Format(dayLayout): {Input: 600_000, Output: 240_000, ByAuth: map[string]int64{"auth-a": 3}}}
	cfg := pluginConfig{PublicURL: "https://claude.example.com", DataDir: `C:\Users\demo\AppData\Roaming\device-invites`}
	page := string(renderPage(st, cfg, now))
	if err := os.MkdirAll("dist", 0o755); err != nil {
		t.Fatal(err)
	}
	for theme, file := range map[string]string{"light": "preview-light.html", "dark": "preview-dark.html"} {
		out := strings.Replace(page, `<html lang="en">`, `<html lang="en" data-theme="`+theme+`">`, 1)
		if err := os.WriteFile(filepath.Join("dist", file), []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	empty := string(renderPage(&State{}, pluginConfig{}, now))
	if err := os.WriteFile(filepath.Join("dist", "preview-empty.html"), []byte(empty), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("dist", "preview-shell.html"), renderShell(), 0o644); err != nil {
		t.Fatal(err)
	}
}
