package main

import (
	"encoding/json"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// usageCacheTTL is how long the built response is reused. One cache serves
// every device, because they all see the same pool.
const usageCacheTTL = time.Minute

// countClaudeAccounts is replaced in tests.
var countClaudeAccounts = realCountClaudeAccounts

type usageWindow struct {
	Percent  float64 `json:"percent"`
	ResetsAt *string `json:"resetsAt"`
}

type usagePool struct {
	Accounts   int          `json:"accounts"`
	InUse      *string      `json:"inUse"`
	FiveHour   *usageWindow `json:"fiveHour"`
	Weekly     *usageWindow `json:"weekly"`
	ObservedAt *string      `json:"observedAt"`
}

type usageResponse struct {
	Pool usagePool `json:"pool"`
}

var (
	usageCacheMu   sync.Mutex
	usageCacheBody []byte
	usageCacheAt   time.Time
)

// realCountClaudeAccounts counts the Claude credentials in host.auth.list that
// are not disabled.
func realCountClaudeAccounts() (int, error) {
	raw, err := callHost(pluginabi.MethodHostAuthList, map[string]any{})
	if err != nil {
		return 0, err
	}
	var resp struct {
		Files []pluginapi.HostAuthFileEntry `json:"files"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return 0, err
	}
	n := 0
	for _, e := range resp.Files {
		if !e.Disabled && (isClaude(e.Provider) || isClaude(e.Type)) {
			n++
		}
	}
	return n, nil
}

func usageJSON(status int, v any) pluginapi.ManagementResponse {
	body, err := json.Marshal(v)
	if err != nil {
		return publicError()
	}
	return publicResp(status, "application/json", body)
}

// serveDeviceUsage answers GET /usage for a device key: the pool's account
// count and the 5-hour and weekly figures of the account that served the
// latest request. It never carries emails, AuthIDs or account names.
func serveDeviceUsage(req pluginapi.ManagementRequest, now time.Time) pluginapi.ManagementResponse {
	if req.Method != http.MethodGet {
		r := usageJSON(http.StatusMethodNotAllowed, map[string]string{"error": "Use GET"})
		r.Headers["allow"] = []string{http.MethodGet}
		return r
	}
	keys := extractDeviceKeys(req.Headers)
	if len(keys) == 0 {
		return usageJSON(http.StatusUnauthorized, map[string]string{"error": msgUnknownKey})
	}
	if _, denial := lookupDeviceKeys(currentStore(), keys); denial != "" {
		return usageJSON(http.StatusUnauthorized, map[string]string{"error": denial})
	}

	inUse, q, known := quotaSnapshot()
	if known {
		refreshQuota(inUse, now) // rate-limits and decides staleness itself; never blocks
	}

	usageCacheMu.Lock()
	defer usageCacheMu.Unlock()
	if usageCacheBody != nil {
		if age := now.Sub(usageCacheAt); age >= 0 && age < usageCacheTTL {
			return publicResp(http.StatusOK, "application/json", usageCacheBody)
		}
	}
	accounts, err := countClaudeAccounts()
	if err != nil {
		accounts = 0
	}
	pool := usagePool{Accounts: accounts}
	if known {
		letter := ensureLabel(currentStore(), inUse)
		pool.InUse = &letter
		pool.FiveHour = windowJSON(q.FiveHour)
		pool.Weekly = windowJSON(q.Weekly)
		if !q.ObservedAt.IsZero() {
			s := q.ObservedAt.UTC().Format(time.RFC3339)
			pool.ObservedAt = &s
		}
	}
	body, mErr := json.Marshal(usageResponse{Pool: pool})
	if mErr != nil {
		return publicError()
	}
	// A failed count, or a body without figures (nothing served yet), is not
	// cached, so the next request retries.
	if err == nil && (pool.FiveHour != nil || pool.Weekly != nil) {
		usageCacheBody, usageCacheAt = body, now
	}
	return publicResp(http.StatusOK, "application/json", body)
}

// windowJSON clamps the percentage to 0-100, rounds it to one decimal, and
// gives an unknown reset time as null.
func windowJSON(w *quotaWindow) *usageWindow {
	if w == nil {
		return nil
	}
	p := w.Percent
	switch {
	case math.IsNaN(p) || p < 0:
		p = 0
	case p > 100:
		p = 100
	}
	out := &usageWindow{Percent: math.Round(p*10) / 10}
	if !w.ResetsAt.IsZero() {
		s := w.ResetsAt.UTC().Format(time.RFC3339)
		out.ResetsAt = &s
	}
	return out
}
