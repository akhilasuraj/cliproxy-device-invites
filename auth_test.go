package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// setupStore points the plugin at a fresh data dir and returns its store.
func setupStore(t *testing.T) *Store {
	t.Helper()
	flushMu.Lock()
	lastFlush = time.Time{}
	flushMu.Unlock()
	t.Cleanup(stopFlushLoop)
	dir := t.TempDir()
	raw, _ := json.Marshal(map[string]any{"config_yaml": []byte("data_dir: '" + filepath.ToSlash(dir) + "'\n")})
	if err := configure(raw); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { currentConfig.Store(pluginConfig{}) })
	return currentStore()
}

func enroll(t *testing.T, s *Store, name string) (Device, string) {
	t.Helper()
	tok, _ := mustInvite(t, s, name, "bolt", "")
	d, key, err := s.Redeem(tok, "linux", t0)
	if err != nil {
		t.Fatal(err)
	}
	return d, key
}

func callAuth(t *testing.T, hdr map[string][]string) pluginapi.FrontendAuthResponse {
	t.Helper()
	req, _ := json.Marshal(pluginapi.FrontendAuthRequest{Method: "POST", Path: "/v1/messages", Headers: http.Header(hdr)})
	raw, err := handleMethod("frontend_auth.authenticate", req)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("bad envelope %s (%v)", raw, err)
	}
	var resp pluginapi.FrontendAuthResponse
	if err := json.Unmarshal(env.Result, &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestNonDeviceKeyNotHandled(t *testing.T) {
	setupStore(t)
	r := callAuth(t, map[string][]string{"Authorization": {"Bearer sk-abc"}})
	if r.Authenticated || r.DenyStatusCode != 0 || r.DenyMessage != "" {
		t.Fatalf("got %+v", r)
	}
}

func TestNoKeyNotHandled(t *testing.T) {
	setupStore(t)
	r := callAuth(t, nil)
	if r.Authenticated || r.DenyStatusCode != 0 || r.DenyMessage != "" {
		t.Fatalf("got %+v", r)
	}
	r = callAuth(t, map[string][]string{"Authorization": {"Basic dvk_x"}})
	if r.Authenticated || r.DenyStatusCode != 0 {
		t.Fatalf("non-bearer must be ignored: %+v", r)
	}
}

func TestUnknownDeviceKeyDenied(t *testing.T) {
	setupStore(t)
	r := callAuth(t, map[string][]string{"X-Api-Key": {"dvk_nope"}})
	if r.Authenticated || r.DenyStatusCode != 401 || r.DenyMessage != "Unknown device key" {
		t.Fatalf("got %+v", r)
	}
}

func TestRevokedDeviceDenied(t *testing.T) {
	s := setupStore(t)
	d, key := enroll(t, s, "Laptop")
	if err := s.Revoke(d.ID, t0); err != nil {
		t.Fatal(err)
	}
	r := callAuth(t, map[string][]string{"x-api-key": {key}})
	if r.Authenticated || r.DenyStatusCode != 401 || r.DenyMessage != "This device's access was revoked" {
		t.Fatalf("got %+v", r)
	}
}

func TestActiveDeviceAccepted(t *testing.T) {
	s := setupStore(t)
	d, key := enroll(t, s, "Laptop")
	r := callAuth(t, map[string][]string{"X-Api-Key": {key}})
	if !r.Authenticated || r.Principal != d.ID || r.Metadata["device_name"] != "Laptop" {
		t.Fatalf("got %+v", r)
	}
	r = callAuth(t, map[string][]string{"authorization": {"bearer   " + key + "  "}})
	if !r.Authenticated || r.Principal != d.ID {
		t.Fatalf("got %+v", r)
	}
	r = callAuth(t, map[string][]string{"AUTHORIZATION": {"Bearer sk-x", "BEARER " + key}})
	if !r.Authenticated || r.Principal != d.ID {
		t.Fatalf("multi-value: %+v", r)
	}
}

func TestMixedHeadersDenyBadDeviceKey(t *testing.T) {
	s := setupStore(t)
	_, key := enroll(t, s, "Laptop")
	r := callAuth(t, map[string][]string{"x-api-key": {"sk-native"}, "Authorization": {"Bearer dvk_unknown"}})
	if r.DenyStatusCode != 401 || r.DenyMessage != "Unknown device key" || r.Authenticated {
		t.Fatalf("got %+v", r)
	}
	// valid key in one header, unknown in the other: still denied
	r = callAuth(t, map[string][]string{"x-api-key": {key}, "Authorization": {"Bearer dvk_unknown"}})
	if r.Authenticated || r.DenyMessage != "Unknown device key" {
		t.Fatalf("got %+v", r)
	}
}

func TestFirstUseFlipsStatus(t *testing.T) {
	s := setupStore(t)
	d, key := enroll(t, s, "Laptop")
	callAuth(t, map[string][]string{"X-Api-Key": {key}})
	s.Read(func(st *State) {
		if got := findDevice(st, d.ID).Status(); got != "Active" {
			t.Fatalf("status %s", got)
		}
	})
	// FirstUsedAt is flushed to disk immediately.
	s2 := OpenStore(s.Path())
	s2.Read(func(st *State) {
		if findDevice(st, d.ID).FirstUsedAt == nil {
			t.Fatal("first use not persisted")
		}
	})
}

func TestLastUsedFlushThrottled(t *testing.T) {
	s := setupStore(t)
	d, key := enroll(t, s, "Laptop")
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	authNow = func() time.Time { return now }
	t.Cleanup(func() { authNow = time.Now })
	h := map[string][]string{"X-Api-Key": {key}}
	callAuth(t, h) // first use: flushed
	now = now.Add(10 * time.Second)
	callAuth(t, h) // within a minute: in memory only
	onDisk := func() time.Time {
		var last time.Time
		OpenStore(s.Path()).Read(func(st *State) { last = *findDevice(st, d.ID).LastUsedAt })
		return last
	}
	if got := onDisk(); !got.Equal(now.Add(-10 * time.Second)) {
		t.Fatalf("expected throttled flush, disk has %v", got)
	}
	now = now.Add(61 * time.Second)
	callAuth(t, h)
	if got := onDisk(); !got.Equal(now) {
		t.Fatalf("expected flush after a minute, disk has %v", got)
	}
}

func TestMalformedRequestIsErrorEnvelope(t *testing.T) {
	setupStore(t)
	raw, err := handleMethod("frontend_auth.authenticate", []byte("{nope"))
	if err != nil {
		return // an error is also acceptable
	}
	var env struct {
		OK bool `json:"ok"`
	}
	_ = json.Unmarshal(raw, &env)
	if env.OK {
		t.Fatalf("got %s", raw)
	}
}

func TestExtractDeviceKeys(t *testing.T) {
	h := http.Header{}
	h["x-api-key"] = []string{"dvk_a", "sk-1"}
	h["Authorization"] = []string{"Bearer dvk_b", "Basic dvk_c"}
	got := extractDeviceKeys(h)
	if len(got) != 2 || got[0] != "dvk_a" || got[1] != "dvk_b" {
		t.Fatalf("got %v", got)
	}
}

func TestStoreTouchFlush(t *testing.T) {
	s := setupStore(t)
	d, _ := enroll(t, s, "Laptop")
	s.Touch(func(st *State) { findDevice(st, d.ID).Name = "Renamed" })
	disk := func() string {
		var n string
		OpenStore(s.Path()).Read(func(st *State) { n = findDevice(st, d.ID).Name })
		return n
	}
	if disk() != "Laptop" {
		t.Fatal("Touch must not save")
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if disk() != "Renamed" {
		t.Fatal("Flush must persist dirty data")
	}
	// Flush when clean is a no-op, even if the file is gone.
	_ = s.Flush()
}

func TestDeletedKeyIsUnknown(t *testing.T) {
	s := setupStore(t)
	d, key := enroll(t, s, "Laptop")
	if err := s.Revoke(d.ID, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDevice(d.ID); err != nil {
		t.Fatal(err)
	}
	r := callAuth(t, map[string][]string{"x-api-key": {key}})
	if r.Authenticated || r.DenyStatusCode != 401 || r.DenyMessage != "Unknown device key" {
		t.Fatalf("got %+v", r)
	}
}
