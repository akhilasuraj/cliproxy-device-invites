package main

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// quotaWindow is one usage window of an account: how full it is (0-100) and
// when it resets.
type quotaWindow struct {
	Percent  float64
	ResetsAt time.Time
}

// accountQuota is what is known about one account's 5-hour and weekly windows.
// A nil window means it has not been seen.
type accountQuota struct {
	FiveHour, Weekly *quotaWindow
	ObservedAt       time.Time
}

// The state is in memory only and guarded by quotaMu.
var (
	quotaMu      sync.Mutex
	quotaByAuth  = map[string]accountQuota{}
	quotaInUse   string // AuthID of the account that served the latest request
	quotaInUseAt time.Time
)

// recordQuota merges the windows found in a response's headers into the
// account's known quota. Windows the headers do not carry keep their old value.
func recordQuota(authID string, h http.Header, at time.Time) {
	if authID == "" {
		return
	}
	five := windowFromHeaders(h, "5h")
	week := windowFromHeaders(h, "7d")
	if five == nil && week == nil {
		return
	}
	quotaMu.Lock()
	defer quotaMu.Unlock()
	q := quotaByAuth[authID]
	if five != nil {
		q.FiveHour = five
	}
	if week != nil {
		q.Weekly = week
	}
	if at.After(q.ObservedAt) {
		q.ObservedAt = at
	}
	quotaByAuth[authID] = q
}

// noteServed marks authID as the account that served a request at the given
// time. An older notice than the one already held is ignored.
func noteServed(authID string, at time.Time) {
	if authID == "" {
		return
	}
	quotaMu.Lock()
	defer quotaMu.Unlock()
	if quotaInUse != "" && at.Before(quotaInUseAt) {
		return
	}
	quotaInUse, quotaInUseAt = authID, at
}

// quotaSnapshot returns the AuthID that served the latest request and its
// quota. ok is false when no request has been served yet.
func quotaSnapshot() (inUse string, q accountQuota, ok bool) {
	quotaMu.Lock()
	defer quotaMu.Unlock()
	if quotaInUse == "" {
		return "", accountQuota{}, false
	}
	return quotaInUse, copyQuota(quotaByAuth[quotaInUse]), true
}

// setQuota replaces an account's known quota (used by the refresh task).
func setQuota(authID string, q accountQuota) {
	if authID == "" {
		return
	}
	quotaMu.Lock()
	defer quotaMu.Unlock()
	quotaByAuth[authID] = copyQuota(q)
}

func copyQuota(q accountQuota) accountQuota {
	if q.FiveHour != nil {
		w := *q.FiveHour
		q.FiveHour = &w
	}
	if q.Weekly != nil {
		w := *q.Weekly
		q.Weekly = &w
	}
	return q
}

// windowFromHeaders reads one unified window (prefix "5h" or "7d") from
// Anthropic response headers. Utilization is sent as a fraction (0.42) and
// the reset time as Unix seconds. It returns nil when the window is absent.
func windowFromHeaders(h http.Header, prefix string) *quotaWindow {
	base := "Anthropic-Ratelimit-Unified-" + prefix
	rawUtil := headerValue(h, base+"-Utilization")
	rawReset := headerValue(h, base+"-Reset")
	rejected := strings.EqualFold(headerValue(h, base+"-Status"), "rejected")
	util, err := strconv.ParseFloat(rawUtil, 64)
	if err != nil || math.IsNaN(util) || math.IsInf(util, 0) || util < 0 {
		if !rejected {
			return nil
		}
		util = 1
	}
	w := &quotaWindow{Percent: math.Round(util*1000) / 10}
	if rejected {
		// Refused on this limit, so it is full whatever the figure says.
		w.Percent = math.Max(w.Percent, 100)
	}
	if reset, ok := parseResetHeader(rawReset); ok {
		w.ResetsAt = reset
	}
	return w
}

func headerValue(h http.Header, name string) string {
	for key, values := range h {
		if strings.EqualFold(key, name) && len(values) > 0 {
			return strings.TrimSpace(values[0])
		}
	}
	return ""
}

func parseResetHeader(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, false
	}
	if secs, err := strconv.ParseInt(raw, 10, 64); err == nil && secs > 0 {
		return time.Unix(secs, 0).UTC(), true
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// isClaude reports whether a provider name from the host means Claude.
func isClaude(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), "claude")
}

// quotaFor returns a copy of what is known about one account's quota.
func quotaFor(authID string) (accountQuota, bool) {
	quotaMu.Lock()
	defer quotaMu.Unlock()
	q, ok := quotaByAuth[authID]
	return copyQuota(q), ok
}
