package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	deviceKeyPrefix = "dvk_"
	flushInterval   = time.Minute
)

// authNow is the clock; tests replace it.
var authNow = time.Now

var (
	flushMu   sync.Mutex
	lastFlush time.Time // global: when LastUsedAt was last written to disk
)

// headerValues returns all values of the header called name, matching the name
// case-insensitively (the host may send any casing).
func headerValues(h http.Header, name string) []string {
	var out []string
	for k, vs := range h {
		if strings.EqualFold(k, name) {
			out = append(out, vs...)
		}
	}
	return out
}

// extractDeviceKeys returns every dvk_ key found in x-api-key and in
// Authorization Bearer values, in that order, without duplicates.
func extractDeviceKeys(h http.Header) []string {
	var keys []string
	seen := map[string]bool{}
	add := func(v string) {
		v = strings.TrimSpace(v)
		if strings.HasPrefix(v, deviceKeyPrefix) && !seen[v] {
			seen[v] = true
			keys = append(keys, v)
		}
	}
	for _, v := range headerValues(h, "x-api-key") {
		add(v)
	}
	for _, v := range headerValues(h, "authorization") {
		v = strings.TrimSpace(v)
		if len(v) > 6 && strings.EqualFold(v[:6], "bearer") && (v[6] == ' ' || v[6] == '\t') {
			add(v[6:])
		}
	}
	return keys
}

func deny(msg string) ([]byte, error) {
	return okEnvelope(pluginapi.FrontendAuthResponse{DenyStatusCode: http.StatusUnauthorized, DenyMessage: msg})
}

const (
	msgUnknownKey = "Unknown device key"
	msgRevokedKey = "This device's access was revoked"
)

// lookupDeviceKeys checks every dvk_ key. Any unknown or revoked key denies
// (denial is the message, unknown first); otherwise dev is the first key's
// active device. keys must not be empty.
func lookupDeviceKeys(store *Store, keys []string) (dev Device, denial string) {
	var matched []Device // active devices, in key order
	unknown, revoked := false, false
	store.Read(func(st *State) {
		for _, k := range keys {
			h := hashSecret(k)
			var found *Device
			for i := range st.Devices {
				if st.Devices[i].KeyHash == h {
					found = &st.Devices[i]
					break
				}
			}
			switch {
			case found == nil:
				unknown = true
			case found.RevokedAt != nil:
				revoked = true
			default:
				matched = append(matched, *found)
			}
		}
	})
	if unknown {
		return Device{}, msgUnknownKey
	}
	if revoked {
		return Device{}, msgRevokedKey
	}
	return matched[0], ""
}

// authenticate handles frontend_auth.authenticate. Requests without a dvk_ key
// are left to other providers (not authenticated, no deny). Any unknown or
// revoked dvk_ key denies, even if another header carries a valid key.
func authenticate(raw []byte) ([]byte, error) {
	var req pluginapi.FrontendAuthRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return errorEnvelope("bad_request", "invalid frontend auth request: "+err.Error()), nil
	}
	keys := extractDeviceKeys(req.Headers)
	if len(keys) == 0 {
		return okEnvelope(pluginapi.FrontendAuthResponse{})
	}
	store := currentStore()
	dev, denial := lookupDeviceKeys(store, keys)
	if denial != "" {
		return deny(denial)
	}
	recordUse(store, dev.ID)
	return okEnvelope(pluginapi.FrontendAuthResponse{
		Authenticated: true,
		Principal:     dev.ID,
		Metadata:      map[string]string{"device_name": dev.Name},
	})
}

// recordUse sets FirstUsedAt (once) and LastUsedAt in memory. The first use is
// flushed to disk at once; later uses flush at most once a minute (one global
// timer, so an idle-then-busy proxy writes at most one file per minute).
// Flush errors are ignored: auth must still succeed.
func recordUse(store *Store, id string) {
	now := authNow()
	first := false
	store.Touch(func(st *State) {
		if d := findDevice(st, id); d != nil {
			if d.FirstUsedAt == nil {
				t := now
				d.FirstUsedAt = &t
				first = true
			}
			t := now
			d.LastUsedAt = &t
		}
	})
	flushMu.Lock()
	due := first || now.Sub(lastFlush) >= flushInterval
	if due {
		lastFlush = now
	}
	flushMu.Unlock()
	if due {
		_ = store.Flush()
	}
}
