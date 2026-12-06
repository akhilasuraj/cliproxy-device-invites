package main

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSafeHandleRecoversPanic(t *testing.T) {
	old := handleMethodFn
	defer func() { handleMethodFn = old }()
	handleMethodFn = func(string, []byte) ([]byte, error) { panic("boom") }
	raw, err := safeHandle("x", nil)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("want panic error, got %v", err)
	}
	if raw != nil {
		t.Errorf("raw should be nil: %s", raw)
	}
	handleMethodFn = func(string, []byte) ([]byte, error) { return []byte("ok"), nil }
	if raw, err := safeHandle("x", nil); err != nil || string(raw) != "ok" {
		t.Errorf("passthrough: %s %v", raw, err)
	}
}

func TestFlushLoopSurvivesPanicAndBadInterval(t *testing.T) {
	setupStore(t)
	stopFlushLoop()
	startFlushLoop(0) // must not panic (NewTicker(0) would)
	if !flushLoopRunning() {
		t.Fatal("not running")
	}
	stopFlushLoop()
}

func TestFlushTickRecovers(t *testing.T) {
	old := flushTick
	defer func() { flushTick = old }()
	var n int32
	flushTick = func() { atomic.AddInt32(&n, 1); panic("tick") }
	stopFlushLoop()
	startFlushLoop(5 * time.Millisecond)
	defer stopFlushLoop()
	deadline := time.Now().Add(2 * time.Second)
	for atomic.LoadInt32(&n) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if atomic.LoadInt32(&n) < 2 {
		t.Fatal("loop died after a panic")
	}
}

func TestScriptsFailureMessage(t *testing.T) {
	for _, kind := range []string{"sh", "ps1"} {
		b, err := renderSetupScript(kind, data("https://x.example.com"))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if !strings.Contains(s, "Fix this, then ask the owner for a new invite link.") || strings.Contains(s, "run the same command again") {
			t.Errorf("%s: wrong failure text", kind)
		}
	}
}

func withCloneCounter(t *testing.T) *int32 {
	t.Helper()
	old := cloneMarshal
	t.Cleanup(func() { cloneMarshal = old })
	var n int32
	cloneMarshal = func(v any) ([]byte, error) { atomic.AddInt32(&n, 1); return old(v) }
	return &n
}

func TestRedeemBadTokenFastPath(t *testing.T) {
	s := newTestStore(t)
	n := withCloneCounter(t)
	if _, _, err := s.Redeem("nope", "linux", t0); !errors.Is(err, ErrInviteUnknown) {
		t.Fatalf("got %v", err)
	}
	if *n != 0 {
		t.Errorf("bad token cloned state %d times", *n)
	}
	tok, _ := mustInvite(t, s, "Lap", "bolt", "")
	atomic.StoreInt32(n, 0)
	if _, _, err := s.Redeem(tok, "linux", t0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Redeem(tok, "linux", t0); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("second: %v", err)
	}
}

func TestCloneErrorStopsUpdateAndPage(t *testing.T) {
	s := setupStore(t)
	old := cloneMarshal
	defer func() { cloneMarshal = old }()
	cloneMarshal = func(any) ([]byte, error) { return nil, errors.New("nope") }
	ran := false
	if err := s.Update(func(*State) error { ran = true; return nil }); err == nil || ran {
		t.Fatalf("Update err=%v ran=%v", err, ran)
	}
	r := callMgmt(t, "GET", mp+"page", "")
	if r.Status != 500 || !strings.Contains(string(r.Body), "error") {
		t.Errorf("page: %d %s", r.Status, r.Body)
	}
}
