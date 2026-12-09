package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	mgmtPrefix     = "/v0/management/" + pluginName + "/"
	resourcePrefix = "/v0/resource/plugins/" + pluginName
)

// LegendEntry maps an account label (A, B, ...) to a readable account name.
type LegendEntry struct{ Label, Account string }

// listAuthAccounts maps AuthID to the account's email. Tests replace it.
var listAuthAccounts = realListAuthAccounts

// realListAuthAccounts reads host.auth.list. The usage records carry the
// credential's ID (HostAuthFileEntry.ID, also matched on AuthIndex), and the
// readable name is the entry's Email, else its Account.
func realListAuthAccounts() (map[string]string, error) {
	raw, err := callHost(pluginabi.MethodHostAuthList, map[string]any{})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Files []json.RawMessage `json:"files"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("decode host.auth.list: %w", err)
	}
	out := map[string]string{}
	for _, f := range resp.Files {
		var e pluginapi.HostAuthFileEntry
		if json.Unmarshal(f, &e) != nil {
			continue
		}
		name := e.Email
		if name == "" {
			name = e.Account
		}
		if name == "" {
			continue
		}
		if e.ID != "" {
			out[e.ID] = name
		}
		if e.AuthIndex != "" {
			out[e.AuthIndex] = name
		}
	}
	return out, nil
}

// labelLegend lists every label with its account, sorted A, B, ..., Z, AA.
// An account with no known email shows its AuthID.
func labelLegend(st *State) []LegendEntry {
	names, err := listAuthAccounts()
	if err != nil {
		names = nil
	}
	out := make([]LegendEntry, 0, len(st.Labels))
	for authID, label := range st.Labels {
		acc := names[authID]
		if acc == "" {
			acc = authID
		}
		out = append(out, LegendEntry{Label: label, Account: acc})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Label, out[j].Label
		if len(a) != len(b) {
			return len(a) < len(b)
		}
		return a < b
	})
	return out
}

func managementRegistration() map[string]any {
	route := func(method, path, desc string) map[string]string {
		return map[string]string{"Method": method, "Path": mgmtPrefix + path, "Description": desc}
	}
	res := func(path, menu, desc string) map[string]string {
		m := map[string]string{"Path": path, "Description": desc}
		if menu != "" {
			m["Menu"] = menu
		}
		return m
	}
	return map[string]any{
		"routes": []map[string]string{
			route(http.MethodGet, "page", "The Device Invites panel content."),
			route(http.MethodPost, "invites", "Create a single-use invite link."),
			route(http.MethodPost, "invites/cancel", "Cancel a pending invite."),
			route(http.MethodPost, "devices/revoke", "Revoke a device."),
			route(http.MethodPost, "devices/delete", "Delete a revoked device."),
			route(http.MethodPost, "devices/delete-revoked", "Delete every revoked device."),
		},
		"resources": []map[string]string{
			res("/devices", pluginTitle, "Invite devices and see how each one uses the proxy."),
			res("/invite", "", "The page an invite link opens."),
			res("/setup.sh", "", "Setup script for macOS and Linux."),
			res("/setup.ps1", "", "Setup script for Windows."),
			res("/usage", "", "Pool usage for the device status line (needs the device key)."),
		},
	}
}

func jsonResponse(status int, v any) ([]byte, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return okEnvelope(pluginapi.ManagementResponse{
		StatusCode: status,
		Headers: http.Header{
			"content-type":  []string{"application/json"},
			"cache-control": []string{"no-store"},
		},
		Body: body,
	})
}

func jsonError(status int, msg string) ([]byte, error) {
	return jsonResponse(status, map[string]string{"error": msg})
}

// actionError maps a store error to a plain-sentence JSON error.
func actionError(err error) ([]byte, error) {
	switch {
	case errors.Is(err, ErrInvalidName):
		return jsonError(400, "Give the device a name of 1 to 60 characters.")
	case errors.Is(err, ErrInvalidCommand):
		return jsonError(400, "The command name must start with a lowercase letter and use only lowercase letters, digits and dashes (up to 32).")
	case errors.Is(err, ErrDeviceUnknown):
		return jsonError(404, "That device doesn't exist.")
	case errors.Is(err, ErrDeviceRevoked):
		return jsonError(409, "That device was revoked. Invite it as a new device.")
	case errors.Is(err, ErrDeviceActive):
		return jsonError(409, "Revoke this device before deleting it.")
	case errors.Is(err, ErrInviteUnknown):
		return jsonError(404, "That invite doesn't exist.")
	case errors.Is(err, ErrInviteUsed):
		return jsonError(409, "That invite was already used.")
	}
	return jsonError(500, "Couldn't save the change. Check the plugin's data folder.")
}

func notFoundText() ([]byte, error) {
	return okEnvelope(pluginapi.ManagementResponse{
		StatusCode: 404,
		Headers: http.Header{
			"content-type":  []string{"text/plain; charset=utf-8"},
			"cache-control": []string{"no-store"},
		},
		Body: []byte("Not found"),
	})
}

func htmlResponse(body []byte) ([]byte, error) {
	return okEnvelope(pluginapi.ManagementResponse{
		StatusCode: 200,
		Headers: http.Header{
			"content-type":  []string{"text/html; charset=utf-8"},
			"cache-control": []string{"no-store"},
		},
		Body: body,
	})
}

// handleManagement serves management.handle: management routes and public resources.
func handleManagement(raw []byte) ([]byte, error) {
	var req pluginapi.ManagementRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("decode management request: %w", err)
		}
	}
	if strings.HasPrefix(req.Path, resourcePrefix+"/") {
		if resp, ok := handlePublic(req); ok {
			return okEnvelope(resp)
		}
		if req.Path == resourcePrefix+"/devices" {
			// The panel shell: no data, only the key form and the loading script.
			return okEnvelope(publicResp(200, "text/html; charset=utf-8", renderShell()))
		}
		return notFoundText()
	}
	if !strings.HasPrefix(req.Path, mgmtPrefix) {
		return jsonError(404, "Not found.")
	}
	route := strings.TrimSuffix(strings.TrimPrefix(req.Path, mgmtPrefix), "/")
	want := http.MethodPost
	switch route {
	case "page":
		want = http.MethodGet
	case "invites", "invites/cancel", "devices/revoke", "devices/delete", "devices/delete-revoked":
	default:
		return jsonError(404, "Not found.")
	}
	if !strings.EqualFold(req.Method, want) {
		return jsonError(405, "Method not allowed.")
	}
	now := authNow()
	st := currentStore()
	if route == "page" {
		// Copy the state under the lock, then render from the copy: the page
		// asks the host for account names, which must not hold the store lock.
		var snap State
		var errSnap error
		st.Read(func(s *State) { snap, errSnap = s.clone() })
		if errSnap != nil {
			return jsonError(500, "Couldn't read the device list. Try again.")
		}
		return htmlResponse(renderPage(&snap, loadedConfig(), now))
	}
	var body struct {
		Name     string `json:"name"`
		Command  string `json:"command"`
		DeviceID string `json:"deviceId"`
		ID       string `json:"id"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return jsonError(400, "The request body isn't valid JSON.")
	}
	switch route {
	case "invites":
		base := loadedConfig().publicBase()
		if base == "" {
			return jsonError(409, "Set the public address in the plugin settings first.")
		}
		token, inv, err := st.CreateInvite(body.Name, body.Command, body.DeviceID, now)
		if err != nil {
			return actionError(err)
		}
		return jsonResponse(200, map[string]string{
			"link":      base + resourcePrefix + "/invite?token=" + token,
			"expiresAt": inv.ExpiresAt.Format(time.RFC3339),
			"id":        inv.ID,
		})
	case "invites/cancel":
		if err := st.CancelInvite(body.ID, now); err != nil {
			return actionError(err)
		}
	case "devices/delete":
		if err := st.DeleteDevice(body.ID); err != nil {
			return actionError(err)
		}
	case "devices/delete-revoked":
		n, err := st.DeleteRevoked()
		if err != nil {
			return actionError(err)
		}
		return jsonResponse(200, map[string]any{"ok": true, "deleted": n})
	default: // devices/revoke
		if err := st.Revoke(body.ID, now); err != nil {
			return actionError(err)
		}
	}
	return jsonResponse(200, map[string]bool{"ok": true})
}
