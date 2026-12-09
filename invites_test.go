package main

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	return OpenStore(filepath.Join(t.TempDir(), "devices.json"))
}

func mustInvite(t *testing.T, s *Store, name, cmd, dev string) (string, Invite) {
	t.Helper()
	tok, inv, err := s.CreateInvite(name, cmd, dev, t0)
	if err != nil {
		t.Fatal(err)
	}
	return tok, inv
}

func TestKeyFormat(t *testing.T) {
	k1, _ := newDeviceKey()
	k2, _ := newDeviceKey()
	id, _ := newDeviceID()
	if !regexp.MustCompile(`^dvk_[A-Za-z0-9_-]{43}$`).MatchString(k1) {
		t.Fatalf("bad key %q", k1)
	}
	if !regexp.MustCompile(`^dev_[A-Za-z0-9_-]{16}$`).MatchString(id) {
		t.Fatalf("bad id %q", id)
	}
	if k1 == k2 {
		t.Fatal("keys equal")
	}
}

func TestCreateInviteValidates(t *testing.T) {
	s := newTestStore(t)
	for _, n := range []string{"  ", strings.Repeat("a", 61)} {
		if _, _, err := s.CreateInvite(n, "bolt", "", t0); !errors.Is(err, ErrInvalidName) {
			t.Fatalf("name %q: %v", n, err)
		}
	}
	for _, c := range []string{"Bolt", "1x", "a b"} {
		if _, _, err := s.CreateInvite("Mac", c, "", t0); !errors.Is(err, ErrInvalidCommand) {
			t.Fatalf("cmd %q: %v", c, err)
		}
	}
	for _, c := range []string{"bolt", "cpa-2"} {
		if _, _, err := s.CreateInvite("Mac", c, "", t0); err != nil {
			t.Fatalf("cmd %q: %v", c, err)
		}
	}
}

func TestInviteExpiresAfter30Minutes(t *testing.T) {
	s := newTestStore(t)
	tok, _ := mustInvite(t, s, "Mac", "bolt", "")
	if _, err := s.PeekInvite(tok, t0.Add(30*time.Minute-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PeekInvite(tok, t0.Add(30*time.Minute)); !errors.Is(err, ErrInviteExpired) {
		t.Fatalf("got %v", err)
	}
}

func TestPeekDoesNotConsume(t *testing.T) {
	s := newTestStore(t)
	tok, _ := mustInvite(t, s, "Mac", "bolt", "")
	for i := 0; i < 3; i++ {
		if _, err := s.PeekInvite(tok, t0); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Redeem(tok, "linux", t0); err != nil {
		t.Fatal(err)
	}
}

func TestRedeemOnce(t *testing.T) {
	s := newTestStore(t)
	tok, _ := mustInvite(t, s, "Mac", "bolt", "")
	_, key, err := s.Redeem(tok, "darwin", t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Redeem(tok, "darwin", t0); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("got %v", err)
	}
	s.Read(func(st *State) {
		if len(st.Devices) != 1 || st.Devices[0].KeyHash != hashSecret(key) || st.Devices[0].Platform != "darwin" {
			t.Fatalf("bad devices %+v", st.Devices)
		}
	})
}

func TestRedeemConcurrent(t *testing.T) {
	s := newTestStore(t)
	tok, _ := mustInvite(t, s, "Mac", "bolt", "")
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, used := 0, 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := s.Redeem(tok, "linux", t0)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
			} else if errors.Is(err, ErrInviteUsed) {
				used++
			}
		}()
	}
	wg.Wait()
	if ok != 1 || used != 19 {
		t.Fatalf("ok=%d used=%d", ok, used)
	}
	s.Read(func(st *State) {
		if len(st.Devices) != 1 {
			t.Fatalf("devices %d", len(st.Devices))
		}
	})
}

func TestReinviteReplacesKey(t *testing.T) {
	s := newTestStore(t)
	tok, _ := mustInvite(t, s, "Mac", "bolt", "")
	d, oldKey, _ := s.Redeem(tok, "darwin", t0)
	used := t0.Add(time.Hour)
	_ = s.Update(func(st *State) error {
		st.Devices[0].FirstUsedAt = &used
		st.Devices[0].LastUsedAt = &used
		return nil
	})
	tok2, inv, err := s.CreateInvite("ignored", "zzz", d.ID, t0)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Name != "Mac" || inv.Command != "bolt" {
		t.Fatalf("inv %+v", inv)
	}
	d2, newKey, err := s.Redeem(tok2, "linux", t0)
	if err != nil {
		t.Fatal(err)
	}
	if d2.ID != d.ID || d2.Name != "Mac" || newKey == oldKey {
		t.Fatalf("bad %+v", d2)
	}
	s.Read(func(st *State) {
		if len(st.Devices) != 1 {
			t.Fatal("device count")
		}
		dd := st.Devices[0]
		if dd.KeyHash != hashSecret(newKey) || dd.KeyHash == hashSecret(oldKey) {
			t.Fatal("key hash")
		}
		if dd.FirstUsedAt == nil || dd.LastUsedAt == nil || !dd.CreatedAt.Equal(t0) || dd.Platform != "linux" {
			t.Fatalf("usage lost %+v", dd)
		}
	})
}

func TestReinviteTargetGoneAfterCreate(t *testing.T) {
	s := newTestStore(t)
	tok, _ := mustInvite(t, s, "Mac", "bolt", "")
	d, _, _ := s.Redeem(tok, "darwin", t0)
	tok2, inv, _ := s.CreateInvite("", "", d.ID, t0)
	_ = s.Update(func(st *State) error { st.Devices[0].RevokedAt = &t0; return nil })
	if _, _, err := s.Redeem(tok2, "linux", t0); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("got %v", err)
	}
	_ = s.Update(func(st *State) error { st.Devices = nil; return nil })
	if _, _, err := s.Redeem(tok2, "linux", t0); !errors.Is(err, ErrDeviceUnknown) {
		t.Fatalf("got %v", err)
	}
	s.Read(func(st *State) {
		for _, v := range st.Invites {
			if v.ID == inv.ID && v.UsedAt != nil {
				t.Fatal("invite consumed")
			}
		}
	})
}

func TestRevoke(t *testing.T) {
	s := newTestStore(t)
	tok, _ := mustInvite(t, s, "Mac", "bolt", "")
	d, _, _ := s.Redeem(tok, "darwin", t0)
	tok2, _ := mustInvite(t, s, "", "", d.ID)
	if err := s.Revoke(d.ID, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.Revoke(d.ID, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	s.Read(func(st *State) {
		if st.Devices[0].Status() != "Revoked" || !st.Devices[0].RevokedAt.Equal(t0) {
			t.Fatalf("%+v", st.Devices[0])
		}
	})
	if _, err := s.PeekInvite(tok2, t0); !errors.Is(err, ErrInviteUnknown) {
		t.Fatalf("pending reinvite not cancelled: %v", err)
	}
	if _, _, err := s.CreateInvite("", "", d.ID, t0); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("got %v", err)
	}
	if err := s.Revoke("dev_nope", t0); !errors.Is(err, ErrDeviceUnknown) {
		t.Fatalf("got %v", err)
	}
	if _, _, err := s.CreateInvite("", "", "dev_nope", t0); !errors.Is(err, ErrDeviceUnknown) {
		t.Fatalf("got %v", err)
	}
}

func TestCancelInvite(t *testing.T) {
	s := newTestStore(t)
	tok, inv := mustInvite(t, s, "Mac", "bolt", "")
	if err := s.CancelInvite(inv.ID, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelInvite(inv.ID, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PeekInvite(tok, t0); !errors.Is(err, ErrInviteUnknown) {
		t.Fatalf("got %v", err)
	}
	if err := s.CancelInvite("inv_nope", t0); !errors.Is(err, ErrInviteUnknown) {
		t.Fatalf("got %v", err)
	}
	tok2, inv2 := mustInvite(t, s, "Mac", "bolt", "")
	_, _, _ = s.Redeem(tok2, "linux", t0)
	if err := s.CancelInvite(inv2.ID, t0); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("got %v", err)
	}
}

func TestPlatformNormalised(t *testing.T) {
	s := newTestStore(t)
	tok, _ := mustInvite(t, s, "Mac", "bolt", "")
	d, _, _ := s.Redeem(tok, "plan9", t0)
	if d.Platform != "unknown" {
		t.Fatal(d.Platform)
	}
}

func TestCreateInvitePrunes(t *testing.T) {
	s := newTestStore(t)
	_, old := mustInvite(t, s, "Old", "bolt", "")
	now := t0.Add(inviteLifetime + 25*time.Hour)
	tokP, pend, err := s.CreateInvite("Pending", "bolt", "", now)
	if err != nil {
		t.Fatal(err)
	}
	now2 := now.Add(10 * time.Minute)
	if _, _, err := s.CreateInvite("Next", "bolt", "", now2); err != nil {
		t.Fatal(err)
	}
	s.Read(func(st *State) {
		ids := map[string]bool{}
		for _, v := range st.Invites {
			ids[v.ID] = true
		}
		if ids[old.ID] || !ids[pend.ID] || len(st.Invites) != 2 {
			t.Fatalf("invites %+v", st.Invites)
		}
	})
	if _, err := s.PeekInvite(tokP, now2); err != nil {
		t.Fatal(err)
	}
}

func TestInvitesSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	s := OpenStore(path)
	tok, _, err := s.CreateInvite("Mac", "bolt", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	s2 := OpenStore(path)
	if _, err := s2.PeekInvite(tok, t0); err != nil {
		t.Fatal(err)
	}
}

func redeemNew(t *testing.T, s *Store, name, cmd string) Device {
	t.Helper()
	tok, _ := mustInvite(t, s, name, cmd, "")
	d, _, err := s.Redeem(tok, "linux", t0)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDeleteDeviceRemovesEverything(t *testing.T) {
	s := newTestStore(t)
	d := redeemNew(t, s, "Mac", "bolt")
	other := redeemNew(t, s, "Linux", "tux")
	tok2, _ := mustInvite(t, s, "", "", d.ID) // used re-invite
	if _, _, err := s.Redeem(tok2, "linux", t0); err != nil {
		t.Fatal(err)
	}
	mustInvite(t, s, "", "", d.ID) // pending re-invite; cancelled by Revoke
	_ = s.Update(func(st *State) error {
		st.Usage[d.ID] = map[string]*DayUsage{"2026-12-05": {Requests: 1}, "2026-12-06": {Requests: 2}}
		st.Usage[other.ID] = map[string]*DayUsage{"2026-12-06": {Requests: 7}}
		st.Labels["a1"] = "A"
		return nil
	})
	if err := s.Revoke(d.ID, t0); err != nil {
		t.Fatal(err)
	}
	s.Read(func(st *State) {
		n := 0
		for _, v := range st.Invites {
			if v.DeviceID == d.ID {
				n++
			}
		}
		if n < 2 {
			t.Fatalf("setup: want 2 invites for the device, got %d", n)
		}
	})
	if err := s.DeleteDevice(d.ID); err != nil {
		t.Fatal(err)
	}
	s.Read(func(st *State) {
		if findDevice(st, d.ID) != nil || findDevice(st, other.ID) == nil || len(st.Devices) != 1 {
			t.Fatalf("devices %+v", st.Devices)
		}
		if _, ok := st.Usage[d.ID]; ok {
			t.Fatal("usage kept")
		}
		for _, v := range st.Invites {
			if v.DeviceID == d.ID {
				t.Fatalf("orphan invite %+v", v)
			}
		}
		if st.Labels["a1"] != "A" || len(st.Labels) != 1 {
			t.Fatalf("labels %v", st.Labels)
		}
		if st.Usage[other.ID]["2026-12-06"].Requests != 7 {
			t.Fatal("other usage touched")
		}
	})
}

func TestDeleteDeviceRefusesActive(t *testing.T) {
	s := newTestStore(t)
	d := redeemNew(t, s, "Mac", "bolt")
	if err := s.DeleteDevice(d.ID); !errors.Is(err, ErrDeviceActive) {
		t.Fatalf("got %v", err)
	}
	s.Read(func(st *State) {
		if findDevice(st, d.ID) == nil {
			t.Fatal("device deleted")
		}
	})
}

func TestDeleteDeviceUnknown(t *testing.T) {
	s := newTestStore(t)
	if err := s.DeleteDevice("dev_nope"); !errors.Is(err, ErrDeviceUnknown) {
		t.Fatalf("got %v", err)
	}
	d := redeemNew(t, s, "Mac", "bolt")
	_ = s.Revoke(d.ID, t0)
	if err := s.DeleteDevice(d.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDevice(d.ID); !errors.Is(err, ErrDeviceUnknown) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestDeleteRevokedCounts(t *testing.T) {
	s := newTestStore(t)
	keep := redeemNew(t, s, "Keep", "keep")
	for _, n := range []string{"a", "b", "c"} {
		d := redeemNew(t, s, n, n)
		if err := s.Revoke(d.ID, t0); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.DeleteRevoked()
	if err != nil || n != 3 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	s.Read(func(st *State) {
		if len(st.Devices) != 1 || st.Devices[0].ID != keep.ID {
			t.Fatalf("devices %+v", st.Devices)
		}
	})
	if n, err := s.DeleteRevoked(); err != nil || n != 0 {
		t.Fatalf("again: n=%d err=%v", n, err)
	}
}

func TestDeletedNameReusable(t *testing.T) {
	s := newTestStore(t)
	d := redeemNew(t, s, "Laptop", "lap")
	_ = s.Revoke(d.ID, t0)
	if err := s.DeleteDevice(d.ID); err != nil {
		t.Fatal(err)
	}
	tok, _, err := s.CreateInvite("Laptop", "lap", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Redeem(tok, "linux", t0); err != nil {
		t.Fatal(err)
	}
}
