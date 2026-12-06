package main

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	usageRetentionDays = 90
	dayLayout          = "2006-01-02"
	defaultFlushEvery  = 30 * time.Second
)

// handleUsage handles usage.handle. Only records made with a known device ID
// count. It uses Store.Touch (in memory); the flush loop saves in batches.
func handleUsage(raw []byte) ([]byte, error) {
	var rec pluginapi.UsageRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return errorEnvelope("bad_request", "invalid usage record: "+err.Error()), nil
	}
	feedQuota(rec)
	if strings.HasPrefix(rec.APIKey, "dev_") {
		at := rec.RequestedAt
		if at.IsZero() {
			at = time.Now()
		}
		at = at.Local()
		day := at.Format(dayLayout)
		cutoff := at.AddDate(0, 0, -usageRetentionDays).Format(dayLayout)
		cached := rec.Detail.CachedTokens
		if cached == 0 {
			cached = rec.Detail.CacheReadTokens
		}
		currentStore().Touch(func(st *State) {
			if findDevice(st, rec.APIKey) == nil {
				return
			}
			st.init()
			days := st.Usage[rec.APIKey]
			if days == nil {
				days = map[string]*DayUsage{}
				st.Usage[rec.APIKey] = days
			}
			for k := range days {
				if k < cutoff {
					delete(days, k)
				}
			}
			u := days[day]
			if u == nil {
				u = &DayUsage{}
				days[day] = u
			}
			u.Requests++
			u.Input += rec.Detail.InputTokens
			u.Output += rec.Detail.OutputTokens
			u.Cached += cached
			if rec.AuthID != "" {
				if u.ByAuth == nil {
					u.ByAuth = map[string]int64{}
				}
				u.ByAuth[rec.AuthID]++
				labelFor(st, rec.AuthID)
			}
		})
	}
	return okEnvelope(struct{}{})
}

// feedQuota learns the account's 5-hour and weekly usage from a Claude
// record's response headers and notes which account served the latest
// request. Failed requests keep their headers (a 429 says a limit is full)
// but do not count as served.
func feedQuota(rec pluginapi.UsageRecord) {
	if !isClaude(rec.Provider) || rec.AuthID == "" {
		return
	}
	at := rec.RequestedAt
	if at.IsZero() {
		at = time.Now()
	}
	if rec.Latency > 0 {
		at = at.Add(rec.Latency)
	}
	currentStore().Touch(func(st *State) { labelFor(st, rec.AuthID) })
	recordQuota(rec.AuthID, rec.ResponseHeaders, at)
	if !rec.Failed {
		noteServed(rec.AuthID, at)
	}
}

// DeviceSummary is one row of the Devices tab.
type DeviceSummary struct {
	Device   Device
	Status   string
	Today    int64 // input+output tokens
	Week     int64 // input+output tokens, last 7 days including today
	MostlyOn string
}

// summaries builds a row for every device (revoked too), newest use first;
// never-used devices go last, ties by name.
func summaries(st *State, now time.Time) []DeviceSummary {
	now = now.Local()
	today := now.Format(dayLayout)
	week := map[string]bool{}
	for i := 0; i < 7; i++ {
		week[now.AddDate(0, 0, -i).Format(dayLayout)] = true
	}
	out := make([]DeviceSummary, 0, len(st.Devices))
	for _, d := range st.Devices {
		s := DeviceSummary{Device: d, Status: d.Status()}
		byAuth := map[string]int64{}
		for day, u := range st.Usage[d.ID] {
			if u == nil {
				continue
			}
			if day == today {
				s.Today += u.Input + u.Output
			}
			if week[day] {
				s.Week += u.Input + u.Output
				for a, n := range u.ByAuth {
					byAuth[a] += n
				}
			}
		}
		var best int64
		for a, n := range byAuth {
			l := st.Labels[a]
			if l == "" {
				continue
			}
			if n > best || (n == best && l < s.MostlyOn) {
				best, s.MostlyOn = n, l
			}
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Device, out[j].Device
		switch {
		case a.LastUsedAt != nil && b.LastUsedAt != nil && !a.LastUsedAt.Equal(*b.LastUsedAt):
			return a.LastUsedAt.After(*b.LastUsedAt)
		case (a.LastUsedAt == nil) != (b.LastUsedAt == nil):
			return a.LastUsedAt != nil
		}
		return a.Name < b.Name
	})
	return out
}

// --- batched saving ---

var (
	flushLoopMu   sync.Mutex
	flushLoopStop chan struct{}
	flushLoopDone chan struct{}
)

// flushTick is one loop tick; a panic in it is swallowed so the loop stays alive.
var flushTick = func() { _ = currentStore().Flush() }

func safeFlushTick() {
	defer func() { _ = recover() }()
	flushTick()
}

// startFlushLoop starts (once) a goroutine that flushes the store every interval.
func startFlushLoop(interval time.Duration) {
	if interval <= 0 {
		interval = defaultFlushEvery
	}
	flushLoopMu.Lock()
	defer flushLoopMu.Unlock()
	if flushLoopStop != nil {
		return
	}
	stop, done := make(chan struct{}), make(chan struct{})
	flushLoopStop, flushLoopDone = stop, done
	go func() {
		defer close(done)
		tk := time.NewTicker(interval)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				safeFlushTick()
			}
		}
	}()
}

// stopFlushLoop stops the goroutine and waits for it. Safe to call repeatedly.
func stopFlushLoop() {
	flushLoopMu.Lock()
	stop, done := flushLoopStop, flushLoopDone
	flushLoopStop, flushLoopDone = nil, nil
	flushLoopMu.Unlock()
	if stop == nil {
		return
	}
	close(stop)
	<-done
}

func flushLoopRunning() bool {
	flushLoopMu.Lock()
	defer flushLoopMu.Unlock()
	return flushLoopStop != nil
}
