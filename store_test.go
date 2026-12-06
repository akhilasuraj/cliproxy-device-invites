package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func TestStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "devices.json")
	s := OpenStore(path)
	now := time.Now().UTC().Truncate(time.Second)
	dev := Device{ID: "dev_1", Name: "Laptop", Command: "bolt", Platform: "linux", KeyHash: "abc", CreatedAt: now}
	inv := Invite{ID: "inv_1", TokenHash: "def", Name: "Phone", Command: "bolt", CreatedAt: now, ExpiresAt: now.Add(30 * time.Minute)}
	err := s.Update(func(st *State) error {
		st.Devices = append(st.Devices, dev)
		st.Invites = append(st.Invites, inv)
		st.Usage["dev_1"] = map[string]*DayUsage{"2026-12-06": {Requests: 2, ByAuth: map[string]int64{"a1": 2}}}
		st.Labels["a1"] = "A"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s2 := OpenStore(path)
	s2.Read(func(st *State) {
		if !reflect.DeepEqual(st.Devices, []Device{dev}) || !reflect.DeepEqual(st.Invites, []Invite{inv}) {
			t.Fatalf("mismatch: %+v", st)
		}
		if st.Usage["dev_1"]["2026-12-06"].ByAuth["a1"] != 2 || st.Labels["a1"] != "A" {
			t.Fatalf("usage/labels mismatch: %+v", st)
		}
	})
}

func TestStoreFileMode0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix modes on windows")
	}
	path := filepath.Join(t.TempDir(), "devices.json")
	s := OpenStore(path)
	if err := s.Update(func(*State) error { return nil }); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
}

func TestStoreCorruptFileMovedAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "devices.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := OpenStore(path)
	s.Read(func(st *State) {
		if len(st.Devices) != 0 || len(st.Invites) != 0 || st.Usage == nil || st.Labels == nil {
			t.Fatalf("expected empty initialised state: %+v", st)
		}
	})
	m, _ := filepath.Glob(filepath.Join(dir, "devices.json.corrupt-*"))
	if len(m) != 1 {
		t.Fatalf("corrupt file not moved aside: %v", m)
	}
	if err := s.Update(func(st *State) error { st.Labels["x"] = "A"; return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestStoreUnwritableDirReturnsError(t *testing.T) {
	dir := t.TempDir()
	afile := filepath.Join(dir, "afile")
	if err := os.WriteFile(afile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := OpenStore(filepath.Join(afile, "devices.json"))
	err := s.Update(func(st *State) error { st.Labels["k"] = "A"; return nil })
	if err == nil {
		t.Fatal("expected error")
	}
	s.Read(func(st *State) {
		if st.Labels["k"] != "A" {
			t.Fatal("in-memory state should keep the mutation")
		}
	})
	if err := s.Update(func(st *State) error { st.Labels["j"] = "B"; return nil }); err == nil {
		t.Fatal("still expected error")
	}
}

func TestStoreUpdatePanicAndFnError(t *testing.T) {
	s := OpenStore(filepath.Join(t.TempDir(), "devices.json"))
	if err := s.Update(func(*State) error { panic("boom") }); err == nil {
		t.Fatal("expected error from panic")
	}
	want := errors.New("nope")
	if err := s.Update(func(*State) error { return want }); !errors.Is(err, want) {
		t.Fatalf("got %v", err)
	}
	if err := s.Update(func(*State) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceStatus(t *testing.T) {
	now := time.Now()
	if got := (Device{}).Status(); got != "Waiting for first use" {
		t.Fatal(got)
	}
	if got := (Device{FirstUsedAt: &now}).Status(); got != "Active" {
		t.Fatal(got)
	}
	if got := (Device{FirstUsedAt: &now, RevokedAt: &now}).Status(); got != "Revoked" {
		t.Fatal(got)
	}
	if got := (Device{RevokedAt: &now}).Status(); got != "Revoked" {
		t.Fatal(got)
	}
}

func TestStoreUpdateRollsBackOnFnFailure(t *testing.T) {
	s := OpenStore(filepath.Join(t.TempDir(), "devices.json"))
	mut := func(st *State) {
		st.Devices = append(st.Devices, Device{ID: "dev_x"})
		st.Usage["dev_x"] = map[string]*DayUsage{"d": {Requests: 1}}
		st.Labels["a"] = "A"
	}
	_ = s.Update(func(st *State) error { st.Labels["keep"] = "K"; return nil })
	for name, fn := range map[string]func(*State) error{
		"error": func(st *State) error { mut(st); return errors.New("bad") },
		"panic": func(st *State) error { mut(st); panic("boom") },
	} {
		if err := s.Update(fn); err == nil {
			t.Fatalf("%s: expected error", name)
		}
		s.Read(func(st *State) {
			if len(st.Devices) != 0 || len(st.Usage) != 0 || len(st.Labels) != 1 || st.Labels["keep"] != "K" {
				t.Fatalf("%s: state not rolled back: %+v", name, st)
			}
		})
	}
}

func TestStoreFailedSaveKeepsMutation(t *testing.T) {
	dir := t.TempDir()
	afile := filepath.Join(dir, "afile")
	if err := os.WriteFile(afile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := OpenStore(filepath.Join(afile, "devices.json"))
	if err := s.Update(func(st *State) error { st.Devices = append(st.Devices, Device{ID: "d"}); return nil }); err == nil {
		t.Fatal("expected save error")
	}
	s.Read(func(st *State) {
		if len(st.Devices) != 1 {
			t.Fatal("mutation should remain after failed save")
		}
	})
}
