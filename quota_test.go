package main

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func resetQuota(t *testing.T) {
	t.Helper()
	clear := func() {
		quotaMu.Lock()
		quotaByAuth = map[string]accountQuota{}
		quotaInUse, quotaInUseAt = "", time.Time{}
		quotaMu.Unlock()
	}
	clear()
	t.Cleanup(clear)
}

func unifiedHeaders(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Set("Anthropic-Ratelimit-Unified-"+kv[i], kv[i+1])
	}
	return h
}

func snapshotOf(t *testing.T, auth string) accountQuota {
	t.Helper()
	quotaMu.Lock()
	defer quotaMu.Unlock()
	return quotaByAuth[auth]
}

func TestRecordQuotaParsesUnifiedHeaders(t *testing.T) {
	resetQuota(t)
	h := unifiedHeaders("5h-Utilization", "0.42", "5h-Reset", "1796600000", "7d-Utilization", "0.613", "7d-Reset", "1797000000")
	recordQuota("a", h, time.Unix(1796000000, 0))
	q := snapshotOf(t, "a")
	if q.FiveHour == nil || q.Weekly == nil {
		t.Fatalf("%+v", q)
	}
	if q.FiveHour.Percent != 42 || q.Weekly.Percent != 61.3 {
		t.Fatalf("%+v %+v", q.FiveHour, q.Weekly)
	}
	if !q.FiveHour.ResetsAt.Equal(time.Unix(1796600000, 0).UTC()) || !q.Weekly.ResetsAt.Equal(time.Unix(1797000000, 0).UTC()) {
		t.Fatalf("%+v %+v", q.FiveHour, q.Weekly)
	}
}

func TestRecordQuotaRejectedMeansFull(t *testing.T) {
	resetQuota(t)
	recordQuota("a", unifiedHeaders("5h-Utilization", "0.9", "5h-Status", "rejected"), time.Now())
	if q := snapshotOf(t, "a"); q.FiveHour == nil || q.FiveHour.Percent != 100 {
		t.Fatalf("%+v", q.FiveHour)
	}
}

func TestRecordQuotaHeaderCaseInsensitive(t *testing.T) {
	resetQuota(t)
	h := http.Header{}
	h["anthropic-ratelimit-unified-5h-utilization"] = []string{"0.42"}
	h["anthropic-ratelimit-unified-7d-utilization"] = []string{"0.613"}
	recordQuota("a", h, time.Now())
	q := snapshotOf(t, "a")
	if q.FiveHour == nil || q.FiveHour.Percent != 42 || q.Weekly == nil || q.Weekly.Percent != 61.3 {
		t.Fatalf("%+v", q)
	}
}

func TestRecordQuotaMergesWindows(t *testing.T) {
	resetQuota(t)
	recordQuota("a", unifiedHeaders("5h-Utilization", "0.1", "7d-Utilization", "0.5"), time.Now())
	recordQuota("a", unifiedHeaders("5h-Utilization", "0.2"), time.Now())
	q := snapshotOf(t, "a")
	if q.FiveHour.Percent != 20 || q.Weekly == nil || q.Weekly.Percent != 50 {
		t.Fatalf("%+v %+v", q.FiveHour, q.Weekly)
	}
}

func TestRecordQuotaNoWindowsChangesNothing(t *testing.T) {
	resetQuota(t)
	recordQuota("a", http.Header{}, time.Now())
	quotaMu.Lock()
	defer quotaMu.Unlock()
	if len(quotaByAuth) != 0 {
		t.Fatalf("%+v", quotaByAuth)
	}
}

func TestNoteServedTracksLatest(t *testing.T) {
	resetQuota(t)
	if _, _, ok := quotaSnapshot(); ok {
		t.Fatal("expected none")
	}
	t0 := time.Now()
	t1, t2 := t0.Add(time.Second), t0.Add(2*time.Second)
	noteServed("A", t1)
	noteServed("B", t2)
	noteServed("A", t0)
	inUse, _, ok := quotaSnapshot()
	if !ok || inUse != "B" {
		t.Fatalf("%q %v", inUse, ok)
	}
}

func TestSetQuotaAndSnapshotCopy(t *testing.T) {
	resetQuota(t)
	setQuota("a", accountQuota{FiveHour: &quotaWindow{Percent: 7}})
	noteServed("a", time.Now())
	_, q, _ := quotaSnapshot()
	if q.FiveHour == nil || q.FiveHour.Percent != 7 {
		t.Fatalf("%+v", q)
	}
	q.FiveHour.Percent = 99
	if _, q2, _ := quotaSnapshot(); q2.FiveHour.Percent != 7 {
		t.Fatal("snapshot aliases internal state")
	}
}

func TestQuotaConcurrent(t *testing.T) {
	resetQuota(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				recordQuota("a", unifiedHeaders("5h-Utilization", "0.3"), time.Now())
				noteServed("a", time.Now())
				setQuota("b", accountQuota{Weekly: &quotaWindow{Percent: 1}})
				quotaSnapshot()
			}
		}()
	}
	wg.Wait()
}

func TestHandleUsageNonDeviceKeyFeedsQuota(t *testing.T) {
	s := setupStore(t)
	resetQuota(t)
	at := time.Now()
	sendUsage(t, pluginapi.UsageRecord{APIKey: "sk-owner", AuthID: "auth-1", Provider: "claude", RequestedAt: at,
		Detail:          pluginapi.UsageDetail{InputTokens: 5, OutputTokens: 5},
		ResponseHeaders: unifiedHeaders("5h-Utilization", "0.25")})
	inUse, q, ok := quotaSnapshot()
	if !ok || inUse != "auth-1" || q.FiveHour == nil || q.FiveHour.Percent != 25 {
		t.Fatalf("%q %+v %v", inUse, q, ok)
	}
	s.Read(func(st *State) {
		if st.Labels["auth-1"] == "" {
			t.Fatalf("no label: %+v", st.Labels)
		}
		if len(st.Usage) != 0 {
			t.Fatalf("device usage added: %+v", st.Usage)
		}
	})
}

func TestHandleUsageFailedRecordSkipsServed(t *testing.T) {
	setupStore(t)
	resetQuota(t)
	now := time.Now()
	noteServed("auth-0", now)
	sendUsage(t, pluginapi.UsageRecord{APIKey: "sk-owner", AuthID: "auth-1", Provider: "claude", RequestedAt: now.Add(time.Minute),
		Failed: true, Failure: pluginapi.UsageFailure{StatusCode: 429},
		ResponseHeaders: unifiedHeaders("5h-Utilization", "0.9", "5h-Status", "rejected")})
	if inUse, _, _ := quotaSnapshot(); inUse != "auth-0" {
		t.Fatalf("inUse changed to %q", inUse)
	}
	if q := snapshotOf(t, "auth-1"); q.FiveHour == nil || q.FiveHour.Percent != 100 {
		t.Fatalf("%+v", q)
	}
}

func TestHandleUsageNonClaudeIgnored(t *testing.T) {
	s := setupStore(t)
	resetQuota(t)
	sendUsage(t, pluginapi.UsageRecord{APIKey: "sk-owner", AuthID: "auth-g", Provider: "gemini", RequestedAt: time.Now(),
		ResponseHeaders: unifiedHeaders("5h-Utilization", "0.5")})
	if _, _, ok := quotaSnapshot(); ok {
		t.Fatal("inUse set")
	}
	if q := snapshotOf(t, "auth-g"); q.FiveHour != nil {
		t.Fatalf("%+v", q)
	}
	s.Read(func(st *State) {
		if len(st.Labels) != 0 {
			t.Fatalf("%+v", st.Labels)
		}
	})
}
