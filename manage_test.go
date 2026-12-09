package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func setPublicURL(t *testing.T, u string) {
	t.Helper()
	cfg := loadedConfig()
	cfg.PublicURL = u
	currentConfig.Store(cfg)
}

type mgmtResp struct {
	Status  int
	Headers http.Header
	Body    []byte
}

func callMgmt(t *testing.T, method, path string, body string) mgmtResp {
	t.Helper()
	req, _ := json.Marshal(pluginapi.ManagementRequest{Method: method, Path: path, Body: []byte(body)})
	raw, err := handleMethod("management.handle", req)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Result pluginapi.ManagementResponse `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	return mgmtResp{env.Result.StatusCode, env.Result.Headers, env.Result.Body}
}

func errMsg(t *testing.T, r mgmtResp) string {
	t.Helper()
	var e struct{ Error string }
	if err := json.Unmarshal(r.Body, &e); err != nil {
		t.Fatalf("body %q: %v", r.Body, err)
	}
	return e.Error
}

const mp = "/v0/management/device-invites/"

func TestRegisterRoutes(t *testing.T) {
	raw, err := handleMethod("management.register", nil)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Result struct {
			Routes    []struct{ Method, Path string }
			Resources []struct{ Path, Menu string }
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range env.Result.Routes {
		got[r.Method+" "+r.Path] = true
	}
	want := []string{"GET " + mp + "page", "POST " + mp + "invites", "POST " + mp + "invites/cancel", "POST " + mp + "devices/revoke", "POST " + mp + "devices/delete", "POST " + mp + "devices/delete-revoked"}
	if len(env.Result.Routes) != 6 {
		t.Fatalf("routes: %v", env.Result.Routes)
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("missing route %s", w)
		}
	}
	res := map[string]string{}
	for _, r := range env.Result.Resources {
		res[r.Path] = r.Menu
		if strings.Contains(r.Path, "management") {
			t.Errorf("public resource %s mentions management", r.Path)
		}
	}
	if len(env.Result.Resources) != 5 {
		t.Fatalf("resources: %v", env.Result.Resources)
	}
	for _, p := range []string{"/devices", "/invite", "/setup.sh", "/setup.ps1", "/usage"} {
		if _, ok := res[p]; !ok {
			t.Errorf("missing resource %s", p)
		}
		if p != "/devices" && res[p] != "" {
			t.Errorf("%s has a menu", p)
		}
	}
	if res["/devices"] != "Device Invites" {
		t.Errorf("menu = %q", res["/devices"])
	}
}

func TestCreateInviteReturnsLink(t *testing.T) {
	setupStore(t)
	setPublicURL(t, "https://x.example.com/")
	r := callMgmt(t, "POST", mp+"invites", `{"name":"Laptop","command":"bolt"}`)
	if r.Status != 200 {
		t.Fatalf("status %d %s", r.Status, r.Body)
	}
	if ct := hdr(r.Headers, "content-type"); ct != "application/json" {
		t.Errorf("content-type %q", ct)
	}
	if hdr(r.Headers, "cache-control") != "no-store" {
		t.Error("no cache-control")
	}
	var out struct{ Link, ExpiresAt, ID string }
	if err := json.Unmarshal(r.Body, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.Link, "https://x.example.com/v0/resource/plugins/device-invites/invite?token=") {
		t.Fatalf("link %q", out.Link)
	}
	if out.ID == "" {
		t.Error("no id")
	}
	if _, err := time.Parse(time.RFC3339, out.ExpiresAt); err != nil {
		t.Errorf("expiresAt: %v", err)
	}
}

func TestCreateInviteWithoutPublicURL(t *testing.T) {
	setupStore(t)
	r := callMgmt(t, "POST", mp+"invites", `{"name":"Laptop"}`)
	if r.Status != 409 || errMsg(t, r) != "Set the public address in the plugin settings first." {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestCreateInviteErrors(t *testing.T) {
	setupStore(t)
	setPublicURL(t, "https://x.example.com")
	if r := callMgmt(t, "POST", mp+"invites", `{"name":" "}`); r.Status != 400 || errMsg(t, r) != "Give the device a name of 1 to 60 characters." {
		t.Errorf("name: %d %s", r.Status, r.Body)
	}
	if r := callMgmt(t, "POST", mp+"invites", `{"name":"a","command":"Bad!"}`); r.Status != 400 || !strings.HasPrefix(errMsg(t, r), "The command name must start") {
		t.Errorf("cmd: %d %s", r.Status, r.Body)
	}
	if r := callMgmt(t, "POST", mp+"invites", `{nope`); r.Status != 400 || errMsg(t, r) != "The request body isn't valid JSON." {
		t.Errorf("json: %d %s", r.Status, r.Body)
	}
	if r := callMgmt(t, "POST", mp+"invites", `{"deviceId":"dev_nope"}`); r.Status != 404 || errMsg(t, r) != "That device doesn't exist." {
		t.Errorf("dev: %d %s", r.Status, r.Body)
	}
}

func TestReinviteRevokedDevice409(t *testing.T) {
	s := setupStore(t)
	setPublicURL(t, "https://x.example.com")
	d, _ := enroll(t, s, "Laptop")
	if r := callMgmt(t, "POST", mp+"devices/revoke", `{"id":"`+d.ID+`"}`); r.Status != 200 || string(r.Body) != `{"ok":true}` {
		t.Fatalf("revoke %d %s", r.Status, r.Body)
	}
	r := callMgmt(t, "POST", mp+"invites", `{"deviceId":"`+d.ID+`"}`)
	if r.Status != 409 || errMsg(t, r) != "That device was revoked. Invite it as a new device." {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestRevokeUnknown404(t *testing.T) {
	setupStore(t)
	r := callMgmt(t, "POST", mp+"devices/revoke", `{"id":"dev_missing"}`)
	if r.Status != 404 || errMsg(t, r) != "That device doesn't exist." {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestCancelInviteRoute(t *testing.T) {
	s := setupStore(t)
	setPublicURL(t, "https://x.example.com")
	tok, inv := mustInvite(t, s, "Laptop", "bolt", "")
	r := callMgmt(t, "POST", mp+"invites/cancel", `{"id":"`+inv.ID+`"}`)
	if r.Status != 200 || string(r.Body) != `{"ok":true}` {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if _, err := s.PeekInvite(tok, t0); !errors.Is(err, ErrInviteUnknown) {
		t.Fatalf("peek: %v", err)
	}
	if r := callMgmt(t, "POST", mp+"invites/cancel", `{"id":"inv_missing"}`); r.Status != 404 || errMsg(t, r) != "That invite doesn't exist." {
		t.Errorf("unknown: %d %s", r.Status, r.Body)
	}
}

func TestCancelUsedInvite409(t *testing.T) {
	s := setupStore(t)
	tok, inv := mustInvite(t, s, "Laptop", "bolt", "")
	if _, _, err := s.Redeem(tok, "linux", t0); err != nil {
		t.Fatal(err)
	}
	r := callMgmt(t, "POST", mp+"invites/cancel", `{"id":"`+inv.ID+`"}`)
	if r.Status != 409 || errMsg(t, r) != "That invite was already used." {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestRoutingErrors(t *testing.T) {
	setupStore(t)
	if r := callMgmt(t, "GET", mp+"nothing", ""); r.Status != 404 || errMsg(t, r) != "Not found." {
		t.Errorf("unknown: %d %s", r.Status, r.Body)
	}
	if r := callMgmt(t, "GET", mp+"invites", ""); r.Status != 405 || errMsg(t, r) != "Method not allowed." {
		t.Errorf("method: %d %s", r.Status, r.Body)
	}
	if r := callMgmt(t, "GET", "/v0/resource/plugins/device-invites/nothing", ""); r.Status != 404 || hdr(r.Headers, "content-type") != "text/plain; charset=utf-8" || string(r.Body) != "Not found" {
		t.Errorf("resource: %d %s %v", r.Status, r.Body, r.Headers)
	}
}

func TestPageRoute(t *testing.T) {
	s := setupStore(t)
	enroll(t, s, "Lap<top>")
	r := callMgmt(t, "GET", mp+"page", "")
	if r.Status != 200 || hdr(r.Headers, "content-type") != "text/html; charset=utf-8" || hdr(r.Headers, "cache-control") != "no-store" {
		t.Fatalf("%d %v", r.Status, r.Headers)
	}
	if !strings.Contains(string(r.Body), "Lap&lt;top&gt;") || strings.Contains(string(r.Body), "Lap<top>") {
		t.Errorf("body not escaped: %s", r.Body)
	}
}

func TestLabelLegend(t *testing.T) {
	s := setupStore(t)
	s.Touch(func(st *State) { labelFor(st, "auth-b"); labelFor(st, "auth-a"); labelFor(st, "auth-c") })
	old := listAuthAccounts
	defer func() { listAuthAccounts = old }()
	listAuthAccounts = func() (map[string]string, error) {
		return map[string]string{"auth-b": "b@example.com", "auth-a": "a@example.com"}, nil
	}
	var got []LegendEntry
	s.Read(func(st *State) { got = labelLegend(st) })
	want := []LegendEntry{{"A", "b@example.com"}, {"B", "a@example.com"}, {"C", "auth-c"}}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("got %v", got)
	}
	listAuthAccounts = func() (map[string]string, error) { return nil, errors.New("down") }
	s.Read(func(st *State) { got = labelLegend(st) })
	if got[0].Account != "auth-b" {
		t.Fatalf("fallback: %v", got)
	}
}

func TestLabelLegendOrder(t *testing.T) {
	st := &State{Labels: map[string]string{"x": "AA", "y": "B", "z": "A", "w": "Z"}}
	old := listAuthAccounts
	defer func() { listAuthAccounts = old }()
	listAuthAccounts = func() (map[string]string, error) { return nil, nil }
	var labels []string
	for _, e := range labelLegend(st) {
		labels = append(labels, e.Label)
	}
	if strings.Join(labels, ",") != "A,B,Z,AA" {
		t.Fatalf("%v", labels)
	}
}

// hdr reads a header stored under its lowercase name, as the plugin writes it.
func hdr(h http.Header, k string) string {
	if v := h[k]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func TestDeleteRoutes(t *testing.T) {
	s := setupStore(t)
	active, _ := enroll(t, s, "Active")
	old, _ := enroll(t, s, "Old")
	if r := callMgmt(t, "POST", mp+"devices/revoke", `{"id":"`+old.ID+`"}`); r.Status != 200 {
		t.Fatalf("revoke %d %s", r.Status, r.Body)
	}
	r := callMgmt(t, "POST", mp+"devices/delete", `{"id":"`+active.ID+`"}`)
	if r.Status != 409 || errMsg(t, r) != "Revoke this device before deleting it." {
		t.Fatalf("active %d %s", r.Status, r.Body)
	}
	if r := callMgmt(t, "GET", mp+"devices/delete", ""); r.Status != 405 {
		t.Fatalf("get %d", r.Status)
	}
	if r := callMgmt(t, "POST", mp+"devices/delete", `{"id":"`+old.ID+`"}`); r.Status != 200 || string(r.Body) != `{"ok":true}` {
		t.Fatalf("revoked %d %s", r.Status, r.Body)
	}
	r = callMgmt(t, "POST", mp+"devices/delete", `{"id":"`+old.ID+`"}`)
	if r.Status != 404 || errMsg(t, r) != "That device doesn't exist." {
		t.Fatalf("again %d %s", r.Status, r.Body)
	}
	if r := callMgmt(t, "POST", mp+"devices/delete", `{"id":"dev_missing"}`); r.Status != 404 {
		t.Fatalf("unknown %d", r.Status)
	}
	for _, n := range []string{"x", "y"} {
		d, _ := enroll(t, s, n)
		_ = s.Revoke(d.ID, t0)
	}
	if r := callMgmt(t, "GET", mp+"devices/delete-revoked", ""); r.Status != 405 {
		t.Fatalf("get all %d", r.Status)
	}
	r = callMgmt(t, "POST", mp+"devices/delete-revoked", `{}`)
	if r.Status != 200 || string(r.Body) != `{"deleted":2,"ok":true}` {
		t.Fatalf("all %d %s", r.Status, r.Body)
	}
	r = callMgmt(t, "POST", mp+"devices/delete-revoked", `{}`)
	if r.Status != 200 || !strings.Contains(string(r.Body), `"deleted":0`) {
		t.Fatalf("none %d %s", r.Status, r.Body)
	}
}
