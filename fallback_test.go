package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// resetFallback gives a test a clean slate and a fake fetcher.
func resetFallback(t *testing.T, fetch func(context.Context, string) (accountQuota, error)) {
	t.Helper()
	quotaMu.Lock()
	quotaByAuth = map[string]accountQuota{}
	quotaMu.Unlock()
	fallbackMu.Lock()
	fallbackTried = map[string]time.Time{}
	fallbackMu.Unlock()
	startFallback()
	orig := fetchAccountUsage
	fetchAccountUsage = fetch
	t.Cleanup(func() {
		stopFallback()
		fetchAccountUsage = orig
		startFallback()
	})
}

func TestMaybeRefreshSkipsFresh(t *testing.T) {
	var calls atomic.Int32
	resetFallback(t, func(context.Context, string) (accountQuota, error) { calls.Add(1); return accountQuota{}, nil })
	now := time.Now()
	setQuota("a", accountQuota{ObservedAt: now.Add(-2 * time.Minute)})
	maybeRefreshQuota("a", now)
	stopFallback()
	if calls.Load() != 0 {
		t.Fatalf("fetched %d times, want 0", calls.Load())
	}
}

func TestMaybeRefreshFetchesStale(t *testing.T) {
	var calls atomic.Int32
	want := accountQuota{FiveHour: &quotaWindow{Percent: 42}, ObservedAt: time.Now()}
	resetFallback(t, func(_ context.Context, id string) (accountQuota, error) {
		if id != "a" {
			t.Errorf("fetched %q", id)
		}
		calls.Add(1)
		return want, nil
	})
	now := time.Now()
	setQuota("a", accountQuota{ObservedAt: now.Add(-11 * time.Minute)})
	maybeRefreshQuota("a", now)
	stopFallback()
	if calls.Load() != 1 {
		t.Fatalf("fetched %d times, want 1", calls.Load())
	}
	q, _ := quotaFor("a")
	if q.FiveHour == nil || q.FiveHour.Percent != 42 {
		t.Fatalf("result not stored: %+v", q)
	}
}

func TestMaybeRefreshUnknownAccountFetches(t *testing.T) {
	var calls atomic.Int32
	resetFallback(t, func(context.Context, string) (accountQuota, error) { calls.Add(1); return accountQuota{}, nil })
	maybeRefreshQuota("new", time.Now())
	stopFallback()
	if calls.Load() != 1 {
		t.Fatalf("fetched %d times, want 1", calls.Load())
	}
}

func TestMaybeRefreshRateLimited(t *testing.T) {
	var calls atomic.Int32
	resetFallback(t, func(context.Context, string) (accountQuota, error) {
		calls.Add(1)
		return accountQuota{}, errors.New("x")
	})
	now := time.Now()
	maybeRefreshQuota("a", now)
	maybeRefreshQuota("a", now.Add(time.Minute))
	fallbackWG.Wait()
	if calls.Load() != 1 {
		t.Fatalf("fetched %d times after 1 minute, want 1", calls.Load())
	}
	maybeRefreshQuota("a", now.Add(5*time.Minute))
	fallbackWG.Wait()
	if calls.Load() != 2 {
		t.Fatalf("fetched %d times after 5 minutes, want 2", calls.Load())
	}
}

func TestMaybeRefreshErrorKeepsOld(t *testing.T) {
	resetFallback(t, func(context.Context, string) (accountQuota, error) { return accountQuota{}, errors.New("boom") })
	now := time.Now()
	old := accountQuota{Weekly: &quotaWindow{Percent: 7}, ObservedAt: now.Add(-11 * time.Minute)}
	setQuota("a", old)
	maybeRefreshQuota("a", now)
	stopFallback()
	q, _ := quotaFor("a")
	if q.Weekly == nil || q.Weekly.Percent != 7 || !q.ObservedAt.Equal(old.ObservedAt) {
		t.Fatalf("old figures lost: %+v", q)
	}
}

func TestMaybeRefreshSurvivesPanic(t *testing.T) {
	resetFallback(t, func(context.Context, string) (accountQuota, error) { panic("bad") })
	maybeRefreshQuota("a", time.Now())
	stopFallback() // would crash the test binary if the panic escaped
}

func TestParseUsageBody(t *testing.T) {
	body := []byte(`{"five_hour":{"utilization":42,"resets_at":"2026-12-06T15:00:00.5+00:00"},
		"seven_day":{"utilization":13.5,"resets_at":"2026-12-10T00:00:00Z"},"seven_day_opus":null}`)
	q, err := parseUsage(body)
	if err != nil {
		t.Fatal(err)
	}
	if q.FiveHour == nil || q.FiveHour.Percent != 42 || !q.FiveHour.ResetsAt.Equal(time.Date(2026, 12, 6, 15, 0, 0, 500000000, time.UTC)) {
		t.Fatalf("five hour: %+v", q.FiveHour)
	}
	if q.Weekly == nil || q.Weekly.Percent != 13.5 || !q.Weekly.ResetsAt.Equal(time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("weekly: %+v", q.Weekly)
	}
	if _, err := parseUsage([]byte(`nope`)); err == nil {
		t.Fatal("bad JSON accepted")
	}
}

func TestTokenStale(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	cases := map[string]bool{
		"2026-12-06T11:00:00Z": true,
		"2026-12-06T12:00:20Z": true,
		"2026-12-06T13:00:00Z": false,
		"":                     false,
		"garbage":              false,
	}
	for in, want := range cases {
		if got := tokenStale(in, now); got != want {
			t.Errorf("tokenStale(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestStopFallbackWaits(t *testing.T) {
	var done atomic.Bool
	release := make(chan struct{})
	resetFallback(t, func(context.Context, string) (accountQuota, error) {
		<-release
		done.Store(true)
		return accountQuota{}, nil
	})
	maybeRefreshQuota("a", time.Now())
	go func() { time.Sleep(50 * time.Millisecond); close(release) }()
	stopFallback()
	if !done.Load() {
		t.Fatal("stopFallback returned before the running fetch finished")
	}
	var calls atomic.Int32
	fetchAccountUsage = func(context.Context, string) (accountQuota, error) { calls.Add(1); return accountQuota{}, nil }
	maybeRefreshQuota("b", time.Now())
	fallbackWG.Wait()
	if calls.Load() != 0 {
		t.Fatal("fetch ran after stopFallback")
	}
}

func TestEmptyUsageResponseIsAnError(t *testing.T) {
	for _, body := range []string{`{}`, `{"five_hour":null,"seven_day":null}`} {
		if q, err := parseUsage([]byte(body)); !errors.Is(err, errNoWindows) || q.FiveHour != nil || q.Weekly != nil {
			t.Fatalf("%s: got %+v, %v", body, q, err)
		}
	}
	// runFetch must then keep the old figures and not stamp ObservedAt.
	old := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	resetFallback(t, func(context.Context, string) (accountQuota, error) { return parseUsage([]byte(`{}`)) })
	setQuota("a", accountQuota{FiveHour: &quotaWindow{Percent: 40}, ObservedAt: old})
	maybeRefreshQuota("a", old.Add(time.Hour))
	stopFallback()
	if q, _ := quotaFor("a"); q.FiveHour == nil || q.FiveHour.Percent != 40 || !q.ObservedAt.Equal(old) {
		t.Fatalf("figures overwritten: %+v", q)
	}
}

func TestStopFallbackCancelsRunningFetch(t *testing.T) {
	started := make(chan struct{})
	resetFallback(t, func(ctx context.Context, _ string) (accountQuota, error) {
		close(started)
		<-ctx.Done()
		return accountQuota{}, ctx.Err()
	})
	maybeRefreshQuota("a", time.Now())
	<-started
	done := make(chan struct{})
	go func() { stopFallback(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stopFallback did not cancel the blocked fetch")
	}
}
