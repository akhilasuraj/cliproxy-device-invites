package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

var usageT0 = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

// usageEnv installs a store, a device, an empty quota tracker, an empty
// response cache, and fakes for the account count and the refresh. It returns
// the device key and the AuthIDs passed to the refresh spy.
func usageEnv(t *testing.T) (key string, counts *int, refreshed *[]string) {
	t.Helper()
	st := setupStore(t)
	_, key = enroll(t, st, "Office Mac")
	resetQuota(t)
	clearCache := func() {
		usageCacheMu.Lock()
		usageCacheBody, usageCacheAt = nil, time.Time{}
		usageCacheMu.Unlock()
	}
	clearCache()
	n := 0
	var mu sync.Mutex
	var got []string
	origCount, origRefresh := countClaudeAccounts, refreshQuota
	countClaudeAccounts = func() (int, error) { n++; return 3, nil }
	refreshQuota = func(id string, _ time.Time) { mu.Lock(); got = append(got, id); mu.Unlock() }
	t.Cleanup(func() { countClaudeAccounts, refreshQuota = origCount, origRefresh; clearCache() })
	return key, &n, &got
}

func usageGet(method string, hdr http.Header, at time.Time) pluginapi.ManagementResponse {
	return serveDeviceUsage(pluginapi.ManagementRequest{Method: method, Path: resBase + "usage", Headers: hdr}, at)
}

func keyHdr(key string) http.Header { return http.Header{"X-Api-Key": {key}} }

func errOf(t *testing.T, r pluginapi.ManagementResponse) string {
	t.Helper()
	var e struct{ Error string }
	if err := json.Unmarshal(r.Body, &e); err != nil {
		t.Fatal(err)
	}
	return e.Error
}

func TestUsageRouteNeedsKey(t *testing.T) {
	key, _, _ := usageEnv(t)
	if r := usageGet("GET", http.Header{}, usageT0); r.StatusCode != 401 || errOf(t, r) != "Unknown device key" {
		t.Fatalf("no key: %d %s", r.StatusCode, r.Body)
	}
	if r := usageGet("GET", keyHdr("dvk_nope"), usageT0); r.StatusCode != 401 || errOf(t, r) != "Unknown device key" {
		t.Fatalf("unknown key: %d %s", r.StatusCode, r.Body)
	}
	if r := usageGet("GET", keyHdr(key), usageT0); r.StatusCode != 200 {
		t.Fatalf("x-api-key: %d %s", r.StatusCode, r.Body)
	}
	if r := usageGet("GET", http.Header{"Authorization": {"Bearer " + key}}, usageT0); r.StatusCode != 200 {
		t.Fatalf("bearer: %d %s", r.StatusCode, r.Body)
	}
	// The key check runs on every request, even with a warm cache.
	st := currentStore()
	if err := st.Update(func(s *State) error { s.Devices[0].RevokedAt = &usageT0; return nil }); err != nil {
		t.Fatal(err)
	}
	if r := usageGet("GET", keyHdr(key), usageT0.Add(time.Second)); r.StatusCode != 401 || errOf(t, r) != "This device's access was revoked" {
		t.Fatalf("revoked: %d %s", r.StatusCode, r.Body)
	}
}

func TestUsageRouteShape(t *testing.T) {
	key, _, _ := usageEnv(t)
	noteServed("auth-1", usageT0)
	setQuota("auth-1", accountQuota{
		FiveHour:   &quotaWindow{Percent: 42, ResetsAt: usageT0.Add(2 * time.Hour)},
		Weekly:     &quotaWindow{Percent: 61.3, ResetsAt: usageT0.Add(48 * time.Hour)},
		ObservedAt: usageT0.Add(-time.Minute),
	})
	r := usageGet("GET", keyHdr(key), usageT0)
	if r.StatusCode != 200 || r.Headers["cache-control"][0] != "no-store" {
		t.Fatalf("%d %v", r.StatusCode, r.Headers)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(r.Body, &top); err != nil || len(top) != 1 {
		t.Fatalf("top level: %s", r.Body)
	}
	var pool map[string]json.RawMessage
	_ = json.Unmarshal(top["pool"], &pool)
	for _, k := range []string{"accounts", "inUse", "fiveHour", "weekly", "observedAt"} {
		if _, ok := pool[k]; !ok {
			t.Fatalf("missing %s in %s", k, r.Body)
		}
	}
	if len(pool) != 5 {
		t.Fatalf("extra keys: %s", r.Body)
	}
	var resp usageResponse
	_ = json.Unmarshal(r.Body, &resp)
	p := resp.Pool
	if p.Accounts != 3 || p.InUse == nil || *p.InUse != "A" || p.FiveHour == nil || p.FiveHour.Percent != 42 ||
		p.Weekly == nil || p.Weekly.Percent != 61.3 {
		t.Fatalf("%s", r.Body)
	}
	if *p.FiveHour.ResetsAt != "2026-12-06T14:00:00Z" || *p.ObservedAt != "2026-12-06T11:59:00Z" {
		t.Fatalf("times: %s", r.Body)
	}
}

func TestUsageRouteNoLeak(t *testing.T) {
	key, _, _ := usageEnv(t)
	orig := listAuthAccounts
	listAuthAccounts = func() (map[string]string, error) { return map[string]string{"auth-1": "owner@example.com"}, nil }
	t.Cleanup(func() { listAuthAccounts = orig })
	noteServed("auth-1", usageT0)
	setQuota("auth-1", accountQuota{FiveHour: &quotaWindow{Percent: 1}, ObservedAt: usageT0})
	body := string(usageGet("GET", keyHdr(key), usageT0).Body)
	for _, bad := range []string{"auth-1", "@", "owner", "example"} {
		if strings.Contains(body, bad) {
			t.Fatalf("%q leaked: %s", bad, body)
		}
	}
}

func TestUsageRouteNoDataYet(t *testing.T) {
	key, _, refreshed := usageEnv(t)
	r := usageGet("GET", keyHdr(key), usageT0)
	if r.StatusCode != 200 {
		t.Fatalf("%d", r.StatusCode)
	}
	var pool map[string]map[string]json.RawMessage
	_ = json.Unmarshal(r.Body, &pool)
	p := pool["pool"]
	for _, k := range []string{"inUse", "fiveHour", "weekly", "observedAt"} {
		if v, ok := p[k]; !ok || string(v) != "null" {
			t.Fatalf("%s = %s in %s", k, v, r.Body)
		}
	}
	if string(p["accounts"]) != "3" {
		t.Fatalf("accounts: %s", r.Body)
	}
	if len(*refreshed) != 0 {
		t.Fatalf("refresh asked for with no account: %v", *refreshed)
	}
}

func TestUsageRouteInUseWithoutFiguresStartsFetch(t *testing.T) {
	key, _, refreshed := usageEnv(t)
	noteServed("auth-1", usageT0)
	r := usageGet("GET", keyHdr(key), usageT0)
	var resp usageResponse
	_ = json.Unmarshal(r.Body, &resp)
	if resp.Pool.InUse == nil || *resp.Pool.InUse != "A" || resp.Pool.FiveHour != nil || resp.Pool.ObservedAt != nil {
		t.Fatalf("%s", r.Body)
	}
	if len(*refreshed) != 1 || (*refreshed)[0] != "auth-1" {
		t.Fatalf("refresh calls: %v", *refreshed)
	}
}

func TestUsageRouteCaches60s(t *testing.T) {
	key, counts, _ := usageEnv(t)
	noteServed("auth-1", usageT0)
	setQuota("auth-1", accountQuota{FiveHour: &quotaWindow{Percent: 5}, ObservedAt: usageT0})
	usageGet("GET", keyHdr(key), usageT0)
	usageGet("GET", keyHdr(key), usageT0.Add(30*time.Second))
	if *counts != 1 {
		t.Fatalf("count calls after 30s: %d", *counts)
	}
	usageGet("GET", keyHdr(key), usageT0.Add(61*time.Second))
	if *counts != 2 {
		t.Fatalf("count calls after 61s: %d", *counts)
	}
}

func TestUsageRouteCountErrorNotCached(t *testing.T) {
	key, counts, _ := usageEnv(t)
	countClaudeAccounts = func() (int, error) { *counts++; return 0, errors.New("host down") }
	usageGet("GET", keyHdr(key), usageT0)
	usageGet("GET", keyHdr(key), usageT0.Add(time.Second))
	if *counts != 2 {
		t.Fatalf("count calls: %d", *counts)
	}
}

func TestUsageRouteStartsFallback(t *testing.T) {
	key, _, refreshed := usageEnv(t)
	noteServed("auth-2", usageT0)
	setQuota("auth-2", accountQuota{FiveHour: &quotaWindow{Percent: 5}, ObservedAt: usageT0.Add(-time.Hour)})
	usageGet("GET", keyHdr(key), usageT0)
	usageGet("GET", keyHdr(key), usageT0.Add(10*time.Second)) // cached response, still asks
	if len(*refreshed) != 2 || (*refreshed)[0] != "auth-2" || (*refreshed)[1] != "auth-2" {
		t.Fatalf("refresh calls: %v", *refreshed)
	}
}

func TestUsageRouteClampsPercent(t *testing.T) {
	key, _, _ := usageEnv(t)
	noteServed("auth-1", usageT0)
	setQuota("auth-1", accountQuota{
		FiveHour:   &quotaWindow{Percent: 137.5},
		Weekly:     &quotaWindow{Percent: -3},
		ObservedAt: usageT0,
	})
	var resp usageResponse
	_ = json.Unmarshal(usageGet("GET", keyHdr(key), usageT0).Body, &resp)
	if resp.Pool.FiveHour.Percent != 100 || resp.Pool.Weekly.Percent != 0 {
		t.Fatalf("%+v %+v", resp.Pool.FiveHour, resp.Pool.Weekly)
	}
	if w := windowJSON(&quotaWindow{Percent: 12.34}); w.Percent != 12.3 {
		t.Fatalf("rounding: %v", w.Percent)
	}
}

func TestUsageRouteZeroResetIsNull(t *testing.T) {
	key, _, _ := usageEnv(t)
	noteServed("auth-1", usageT0)
	setQuota("auth-1", accountQuota{FiveHour: &quotaWindow{Percent: 50}, ObservedAt: usageT0})
	r := usageGet("GET", keyHdr(key), usageT0)
	if !strings.Contains(string(r.Body), `"fiveHour":{"percent":50,"resetsAt":null}`) {
		t.Fatalf("%s", r.Body)
	}
}

func TestUsageRouteGETOnly(t *testing.T) {
	key, _, _ := usageEnv(t)
	r := usageGet("POST", keyHdr(key), usageT0)
	if r.StatusCode != 405 || len(r.Headers["allow"]) != 1 || r.Headers["allow"][0] != "GET" {
		t.Fatalf("%d %v", r.StatusCode, r.Headers)
	}
}

func TestUsageRouteThroughHandlePublic(t *testing.T) {
	key, _, _ := usageEnv(t)
	req, _ := json.Marshal(pluginapi.ManagementRequest{Method: "GET", Path: resBase + "usage", Headers: keyHdr(key)})
	raw, err := handleMethod("management.handle", req)
	var env struct {
		Result pluginapi.ManagementResponse `json:"result"`
	}
	if err != nil || json.Unmarshal(raw, &env) != nil || env.Result.StatusCode != 200 || !strings.Contains(string(env.Result.Body), `"pool"`) {
		t.Fatalf("%v %s", err, raw)
	}
}

func TestUsageRouteColdStartBodyNotCached(t *testing.T) {
	key, _, _ := usageEnv(t)
	usageGet("GET", keyHdr(key), usageT0) // empty tracker: all-null body
	noteServed("auth-1", usageT0.Add(time.Second))
	setQuota("auth-1", accountQuota{FiveHour: &quotaWindow{Percent: 12}, ObservedAt: usageT0.Add(time.Second)})
	r := usageGet("GET", keyHdr(key), usageT0.Add(10*time.Second))
	var resp usageResponse
	_ = json.Unmarshal(r.Body, &resp)
	if resp.Pool.InUse == nil || resp.Pool.FiveHour == nil || resp.Pool.FiveHour.Percent != 12 {
		t.Fatalf("figures not shown after cold start: %s", r.Body)
	}
}
