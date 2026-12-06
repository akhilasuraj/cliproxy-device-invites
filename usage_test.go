package main

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func sendUsage(t *testing.T, rec pluginapi.UsageRecord) []byte {
	t.Helper()
	raw, _ := json.Marshal(rec)
	out, err := handleMethod("usage.handle", raw)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func dayKey(tm time.Time) string { return tm.Local().Format("2006-01-02") }

func rec(key, auth string, at time.Time, in, out, cached int64) pluginapi.UsageRecord {
	return pluginapi.UsageRecord{APIKey: key, AuthID: auth, RequestedAt: at, Detail: pluginapi.UsageDetail{InputTokens: in, OutputTokens: out, CachedTokens: cached}}
}

func TestUsageIgnoresNonDevice(t *testing.T) {
	s := setupStore(t)
	enroll(t, s, "Laptop")
	sendUsage(t, rec("sk-abc", "x", time.Now(), 5, 5, 0))
	sendUsage(t, rec("dev_unknown", "x", time.Now(), 5, 5, 0))
	sendUsage(t, rec("", "x", time.Now(), 5, 5, 0))
	s.Read(func(st *State) {
		if len(st.Usage) != 0 || len(st.Labels) != 0 {
			t.Fatalf("state changed: %+v %+v", st.Usage, st.Labels)
		}
	})
}

func TestUsageMalformedJSON(t *testing.T) {
	setupStore(t)
	out, err := handleMethod("usage.handle", []byte("{nope"))
	if err != nil || len(out) == 0 {
		t.Fatalf("%v %s", err, out)
	}
	var env struct {
		OK bool `json:"ok"`
	}
	json.Unmarshal(out, &env)
	if env.OK {
		t.Fatal("expected error envelope")
	}
}

func TestUsageAccumulatesPerDay(t *testing.T) {
	s := setupStore(t)
	d, _ := enroll(t, s, "Laptop")
	now := time.Now()
	sendUsage(t, rec(d.ID, "x", now, 10, 20, 3))
	r2 := rec(d.ID, "x", now, 1, 2, 1)
	r2.Failed = true
	sendUsage(t, r2)
	sendUsage(t, rec(d.ID, "x", now.AddDate(0, 0, -8), 100, 100, 0))
	s.Read(func(st *State) {
		u := st.Usage[d.ID][dayKey(now)]
		if u.Requests != 2 || u.Input != 11 || u.Output != 22 || u.Cached != 4 || u.ByAuth["x"] != 2 {
			t.Fatalf("%+v", u)
		}
		sum := summaries(st, now)
		if len(sum) != 1 || sum[0].Today != 33 || sum[0].Week != 33 {
			t.Fatalf("%+v", sum)
		}
	})
}

func TestUsageZeroTimeUsesNow(t *testing.T) {
	s := setupStore(t)
	d, _ := enroll(t, s, "Laptop")
	sendUsage(t, rec(d.ID, "x", time.Time{}, 1, 1, 0))
	s.Read(func(st *State) {
		if st.Usage[d.ID][dayKey(time.Now())] == nil {
			t.Fatal("no entry for today")
		}
	})
}

func TestUsageRevokedDeviceStillCounts(t *testing.T) {
	s := setupStore(t)
	d, _ := enroll(t, s, "Laptop")
	n := time.Now()
	s.Update(func(st *State) error { findDevice(st, d.ID).RevokedAt = &n; return nil })
	sendUsage(t, rec(d.ID, "x", n, 1, 1, 0))
	s.Read(func(st *State) {
		if st.Usage[d.ID][dayKey(n)] == nil {
			t.Fatal("not counted")
		}
	})
}

func TestLabelsStableAndSequential(t *testing.T) {
	s := setupStore(t)
	d, _ := enroll(t, s, "Laptop")
	for _, a := range []string{"x", "y", "x", "z", ""} {
		sendUsage(t, rec(d.ID, a, time.Now(), 1, 1, 0))
	}
	check := func(st *State) {
		if st.Labels["x"] != "A" || st.Labels["y"] != "B" || st.Labels["z"] != "C" || len(st.Labels) != 3 {
			t.Fatalf("%v", st.Labels)
		}
		if _, ok := st.Usage[d.ID][dayKey(time.Now())].ByAuth[""]; ok {
			t.Fatal("empty auth counted")
		}
	}
	s.Read(check)
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	OpenStore(s.Path()).Read(check)
}

func TestLabelFor(t *testing.T) {
	st := &State{Labels: map[string]string{}}
	want := map[int]string{0: "A", 25: "Z", 26: "AA", 27: "AB", 51: "AZ", 52: "BA", 701: "ZZ", 702: "AAA"}
	for i := 0; i < 703; i++ {
		l := labelFor(st, "id"+strconv.Itoa(i))
		st.Labels["id"+strconv.Itoa(i)] = l
		if w, ok := want[i]; ok && l != w {
			t.Fatalf("%d: %q want %q", i, l, w)
		}
	}
	if labelFor(st, "") != "" {
		t.Fatal("empty auth labelled")
	}
	if labelFor(st, "id0") != "A" {
		t.Fatal("not stable")
	}
}

func TestMostlyOn(t *testing.T) {
	s := setupStore(t)
	d, _ := enroll(t, s, "Laptop")
	now := time.Now()
	for i := 0; i < 5; i++ {
		sendUsage(t, rec(d.ID, "x", now, 1, 1, 0))
	}
	sendUsage(t, rec(d.ID, "y", now, 1, 1, 0))
	sendUsage(t, rec(d.ID, "y", now, 1, 1, 0))
	s.Read(func(st *State) {
		if got := summaries(st, now)[0].MostlyOn; got != "A" {
			t.Fatalf("%q", got)
		}
	})
}

func TestMostlyOnTieAndEmpty(t *testing.T) {
	st := &State{
		Devices: []Device{{ID: "d1", Name: "a"}, {ID: "d2", Name: "b"}},
		Labels:  map[string]string{"x": "A", "y": "B"},
		Usage:   map[string]map[string]*DayUsage{"d1": {dayKey(time.Now()): {Requests: 2, ByAuth: map[string]int64{"y": 1, "x": 1}}}},
	}
	got := summaries(st, time.Now())
	if got[0].MostlyOn != "A" || got[1].MostlyOn != "" {
		t.Fatalf("%+v", got)
	}
}

func TestSummariesSortAndWeekWindow(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.Local)
	t1, t2 := now.Add(-time.Hour), now.Add(-time.Minute)
	st := &State{
		Devices: []Device{
			{ID: "d1", Name: "b-never"}, {ID: "d2", Name: "a-never"},
			{ID: "d3", Name: "old", LastUsedAt: &t1}, {ID: "d4", Name: "new", LastUsedAt: &t2, RevokedAt: &t2},
		},
		Usage: map[string]map[string]*DayUsage{"d3": {
			"2026-12-06": {Input: 1, Output: 1},
			"2026-12-12": {Input: 1000},             // future key: out of window
			"2026-11-30": {Input: 10, Output: 10},   // 6 days ago: in
			"2026-11-29": {Input: 100, Output: 100}, // 7 days ago: out
		}},
	}
	got := summaries(st, now)
	for i, id := range []string{"d4", "d3", "d2", "d1"} {
		if got[i].Device.ID != id {
			t.Fatalf("order %d: %s", i, got[i].Device.ID)
		}
	}
	if got[0].Status != "Revoked" || got[1].Today != 2 || got[1].Week != 22 {
		t.Fatalf("%+v", got[1])
	}
}

func TestUsageRetention90Days(t *testing.T) {
	s := setupStore(t)
	d, _ := enroll(t, s, "Laptop")
	now := time.Now()
	sendUsage(t, rec(d.ID, "x", now.AddDate(0, 0, -91), 1, 1, 0))
	sendUsage(t, rec(d.ID, "x", now.AddDate(0, 0, -90), 1, 1, 0))
	sendUsage(t, rec(d.ID, "x", now, 1, 1, 0))
	s.Read(func(st *State) {
		days := st.Usage[d.ID]
		if len(days) != 2 || days[dayKey(now.AddDate(0, 0, -91))] != nil || days[dayKey(now.AddDate(0, 0, -90))] == nil {
			t.Fatalf("%v", days)
		}
	})
}

func TestFlushLoopStartStop(t *testing.T) {
	s := setupStore(t)
	d, _ := enroll(t, s, "Laptop")
	sendUsage(t, rec(d.ID, "x", time.Now(), 1, 1, 0))
	startFlushLoop(5 * time.Millisecond)
	startFlushLoop(5 * time.Millisecond) // idempotent
	t.Cleanup(stopFlushLoop)
	deadline := time.Now().Add(2 * time.Second)
	for {
		ok := false
		OpenStore(s.Path()).Read(func(st *State) { ok = st.Usage[d.ID] != nil })
		if ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never flushed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	stopFlushLoop()
	stopFlushLoop() // idempotent
	if flushLoopRunning() {
		t.Fatal("still running")
	}
}

func TestShutdownFlushes(t *testing.T) {
	s := setupStore(t)
	d, _ := enroll(t, s, "Laptop")
	sendUsage(t, rec(d.ID, "x", time.Now(), 1, 1, 0))
	shutdownPlugin()
	OpenStore(s.Path()).Read(func(st *State) {
		if st.Usage[d.ID] == nil {
			t.Fatal("not flushed on shutdown")
		}
	})
}

func TestFeedQuotaMarksStoreDirtyOnlyForNewLabel(t *testing.T) {
	st := setupStore(t)
	rec := pluginapi.UsageRecord{Provider: "claude", AuthID: "auth-1"}
	feedQuota(rec)
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	feedQuota(rec) // same account: nothing new to save
	st.mu.Lock()
	dirty := st.dirty
	st.mu.Unlock()
	if dirty {
		t.Fatal("known account marked the store dirty")
	}
	feedQuota(pluginapi.UsageRecord{Provider: "claude", AuthID: "auth-2"})
	st.mu.Lock()
	dirty = st.dirty
	st.mu.Unlock()
	if !dirty {
		t.Fatal("new label did not mark the store dirty")
	}
}
