package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// When no recent 5-hour/weekly figures are known for an account (no response
// headers seen lately), they are fetched in the background from Anthropic's
// OAuth usage endpoint with that account's own token.
const (
	usageURL           = "https://api.anthropic.com/api/oauth/usage"
	usageHTTPTimeout   = 10 * time.Second
	usageUserAgent     = "claude-cli/2.1.280 (external, cli)"
	usageAnthropicBeta = "oauth-2025-04-20"
	tokenRenewSlack    = 30 * time.Second // a token this close to expiry is left for the proxy to renew
	quotaStaleAfter    = 10 * time.Minute // figures older than this are fetched again
	fetchRetryEvery    = 5 * time.Minute  // at most one fetch attempt per account in this time
)

var (
	errTokenRenewing = errors.New("waiting for the proxy to renew the login")
	errNoAccessToken = errors.New("credential has no access_token")
	errNoWindows     = errors.New("usage response has no windows")
)

// fetchAccountUsage is replaced in tests.
var fetchAccountUsage = realFetchAccountUsage

// refreshQuota is the entry point other code calls, so tests can spy on it.
var refreshQuota = maybeRefreshQuota

var (
	fallbackMu      sync.Mutex
	fallbackStopped bool
	fallbackWG      sync.WaitGroup
	fallbackTried   = map[string]time.Time{} // last attempt per account

	// fallbackCtx is cancelled by stopFallback so a running fetch ends at once.
	fallbackCtx, fallbackCancel = context.WithCancel(context.Background())
)

// startFallback allows fetches (again, after a stop).
func startFallback() {
	fallbackMu.Lock()
	fallbackCancel() // release a previous context
	fallbackCtx, fallbackCancel = context.WithCancel(context.Background())
	fallbackStopped = false
	fallbackMu.Unlock()
}

// stopFallback refuses new fetches and waits for the running ones, so nothing
// calls the host after shutdown. Running fetches are cancelled, so the wait is short.
func stopFallback() {
	fallbackMu.Lock()
	fallbackStopped = true
	fallbackCancel() // ends running HTTP requests, so the wait is short
	fallbackMu.Unlock()
	fallbackWG.Wait()
}

// maybeRefreshQuota starts a background fetch of authID's usage when its
// figures are missing or older than quotaStaleAfter, at most once per
// fetchRetryEvery per account. It never blocks.
func maybeRefreshQuota(authID string, now time.Time) {
	if authID == "" {
		return
	}
	fallbackMu.Lock()
	defer fallbackMu.Unlock()
	if fallbackStopped {
		return
	}
	if last, ok := fallbackTried[authID]; ok && now.Sub(last) < fetchRetryEvery {
		return
	}
	if q, ok := quotaFor(authID); ok && !q.ObservedAt.IsZero() && now.Sub(q.ObservedAt) <= quotaStaleAfter {
		return
	}
	fallbackTried[authID] = now
	fallbackWG.Add(1)
	go runFetch(fallbackCtx, authID, now)
}

func runFetch(parent context.Context, authID string, started time.Time) {
	defer fallbackWG.Done()
	// A plugin panic would take the whole proxy down.
	defer func() {
		_ = recover() // the old figures stay
	}()
	ctx, cancel := context.WithTimeout(parent, usageHTTPTimeout)
	defer cancel()
	q, err := fetchAccountUsage(ctx, authID)
	if err != nil {
		return // the old figures stay; the next attempt is at least fetchRetryEvery away
	}
	if q.ObservedAt.IsZero() {
		q.ObservedAt = time.Now()
	}
	// Headers seen while the fetch was running are newer; keep them.
	if cur, ok := quotaFor(authID); ok && cur.ObservedAt.After(started) {
		return
	}
	setQuota(authID, q)
}

// realFetchAccountUsage reads the account's token from the host and asks
// Anthropic for its usage.
func realFetchAccountUsage(ctx context.Context, authID string) (accountQuota, error) {
	index, err := authIndexFor(authID)
	if err != nil {
		return accountQuota{}, err
	}
	raw, err := callHost(pluginabi.MethodHostAuthGet, pluginapi.HostAuthGetRequest{AuthIndex: index})
	if err != nil {
		return accountQuota{}, fmt.Errorf("read credential: %w", err)
	}
	var got pluginapi.HostAuthGetResponse
	if err := json.Unmarshal(raw, &got); err != nil {
		return accountQuota{}, fmt.Errorf("decode credential: %w", err)
	}
	var cred struct {
		AccessToken string `json:"access_token"`
		Expired     string `json:"expired"`
	}
	if err := json.Unmarshal(got.JSON, &cred); err != nil {
		return accountQuota{}, fmt.Errorf("decode credential: %w", err)
	}
	if strings.TrimSpace(cred.AccessToken) == "" {
		return accountQuota{}, errNoAccessToken
	}
	if tokenStale(cred.Expired, time.Now()) {
		return accountQuota{}, errTokenRenewing
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, usageURL, nil)
	if err != nil {
		return accountQuota{}, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cred.AccessToken))
	req.Header.Set("anthropic-beta", usageAnthropicBeta)
	req.Header.Set("User-Agent", usageUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return accountQuota{}, fmt.Errorf("usage request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return accountQuota{}, fmt.Errorf("usage endpoint returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return accountQuota{}, fmt.Errorf("read usage: %w", err)
	}
	q, err := parseUsage(body)
	if err != nil {
		return accountQuota{}, err
	}
	q.ObservedAt = time.Now()
	return q, nil
}

// authIndexFor maps the AuthID of a usage record to the credential index
// host.auth.get needs.
func authIndexFor(authID string) (string, error) {
	raw, err := callHost(pluginabi.MethodHostAuthList, map[string]any{})
	if err != nil {
		return "", fmt.Errorf("list credentials: %w", err)
	}
	var resp struct {
		Files []pluginapi.HostAuthFileEntry `json:"files"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", fmt.Errorf("decode credential list: %w", err)
	}
	for _, e := range resp.Files {
		if e.ID == authID && e.AuthIndex != "" {
			return e.AuthIndex, nil
		}
	}
	return "", errors.New("credential not found")
}

// tokenStale reports whether the access token has expired or is about to. An
// unknown or unreadable expiry counts as fresh, so the usage endpoint decides.
func tokenStale(expired string, now time.Time) bool {
	exp, err := time.Parse(time.RFC3339, strings.TrimSpace(expired))
	return err == nil && now.Add(tokenRenewSlack).After(exp)
}

// parseUsage reads the five_hour and seven_day windows of the usage endpoint.
// Utilization there is already a percentage. A body with neither window is an
// error, so a fetch never replaces real figures with nothing.
func parseUsage(body []byte) (accountQuota, error) {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return accountQuota{}, fmt.Errorf("decode usage: %w", err)
	}
	q := accountQuota{
		FiveHour: usageWindowOf(payload["five_hour"]),
		Weekly:   usageWindowOf(payload["seven_day"]),
	}
	if q.FiveHour == nil && q.Weekly == nil {
		return accountQuota{}, errNoWindows // would overwrite real figures with nothing
	}
	return q, nil
}

func usageWindowOf(raw json.RawMessage) *quotaWindow {
	if len(raw) == 0 {
		return nil
	}
	var w struct {
		Utilization *float64 `json:"utilization"`
		ResetsAt    *string  `json:"resets_at"`
	}
	if err := json.Unmarshal(raw, &w); err != nil || (w.Utilization == nil && w.ResetsAt == nil) {
		return nil
	}
	out := &quotaWindow{}
	if w.Utilization != nil {
		out.Percent = *w.Utilization
	}
	if w.ResetsAt != nil {
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*w.ResetsAt)); err == nil {
			out.ResetsAt = t
		}
	}
	return out
}
