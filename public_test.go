package main

import (
	"encoding/json"
	"html"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	pubBase    = "https://proxy.example.com"
	resBase    = "/v0/resource/plugins/device-invites/"
	usedMsg    = "This invite was already used or has expired. Ask for a new link."
	invalidMsg = "This invite link isn't valid any more. Ask for a new one."
)

// publicEnv installs a fresh store, a public URL and a fixed clock.
func publicEnv(t *testing.T) *Store {
	t.Helper()
	st := setupStore(t)
	authNow = func() time.Time { return t0.Add(time.Minute) }
	t.Cleanup(func() { authNow = time.Now })
	setPublicURL(t, pubBase)
	return st
}

func getRes(t *testing.T, name string, q url.Values) mgmtResp {
	t.Helper()
	req, _ := json.Marshal(pluginapi.ManagementRequest{Method: "GET", Path: resBase + name, Query: q})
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

func tq(tok string, kv ...string) url.Values {
	q := url.Values{"token": {tok}}
	for i := 0; i+1 < len(kv); i += 2 {
		q.Set(kv[i], kv[i+1])
	}
	return q
}

func TestInvitePageDoesNotConsume(t *testing.T) {
	st := publicEnv(t)
	tok, _ := mustInvite(t, st, "Office Mac", "bolt", "")
	for i := 0; i < 2; i++ {
		r := getRes(t, "invite", tq(tok))
		if r.Status != 200 || !strings.Contains(string(r.Body), "Office Mac") {
			t.Fatalf("invite page: %d %s", r.Status, r.Body)
		}
	}
	r := getRes(t, "setup.sh", tq(tok, "platform", "Linux"))
	if !strings.Contains(string(r.Body), "dvk_") {
		t.Fatalf("setup.sh did not redeem: %s", r.Body)
	}
}

func TestInvitePageInvalidIsGeneric(t *testing.T) {
	st := publicEnv(t)
	used, _ := mustInvite(t, st, "A", "bolt", "")
	getRes(t, "setup.sh", tq(used))
	old, _, err := st.CreateInvite("B", "bolt", "", t0.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var first []byte
	for i, tok := range []string{"nope", old, used, ""} {
		r := getRes(t, "invite", tq(tok))
		if !strings.Contains(html.UnescapeString(string(r.Body)), invalidMsg) {
			t.Fatalf("missing message: %s", r.Body)
		}
		if i == 0 {
			first = r.Body
		} else if string(r.Body) != string(first) {
			t.Fatalf("body %d differs", i)
		}
		if tok != "" && strings.Contains(string(r.Body), tok) {
			t.Fatal("token echoed")
		}
	}
}

func TestSetupScriptRedeemsOnce(t *testing.T) {
	st := publicEnv(t)
	tok, _ := mustInvite(t, st, "Office Mac", "bolt", "")
	a := string(getRes(t, "setup.sh", tq(tok, "platform", "Linux")).Body)
	if !strings.Contains(a, "dvk_") || !strings.Contains(a, pubBase) {
		t.Fatalf("first: %s", a)
	}
	b := string(getRes(t, "setup.sh", tq(tok)).Body)
	if !strings.Contains(b, usedMsg) || strings.Contains(b, "dvk_") {
		t.Fatalf("second: %s", b)
	}
}

func TestViewModeDoesNotRedeem(t *testing.T) {
	st := publicEnv(t)
	tok, _ := mustInvite(t, st, "Office Mac", "bolt", "")
	for _, n := range []string{"setup.sh", "setup.ps1"} {
		v := string(getRes(t, n, tq(tok, "view", "1")).Body)
		if !strings.Contains(v, "dvk_WILL_BE_CREATED_WHEN_YOU_RUN_IT") {
			t.Fatalf("%s view: %s", n, v)
		}
	}
	if !strings.Contains(string(getRes(t, "setup.ps1", tq(tok)).Body), "dvk_") {
		t.Fatal("real fetch did not redeem")
	}
	v := string(getRes(t, "setup.sh", tq(tok, "view", "1")).Body)
	if !strings.Contains(v, usedMsg) || strings.Contains(v, "dvk_") {
		t.Fatalf("view after use: %s", v)
	}
}

func TestPublicPagesNoExternalURLs(t *testing.T) {
	st := publicEnv(t)
	tok, _ := mustInvite(t, st, "Office Mac", "bolt", "")
	for _, tk := range []string{tok, "bad"} {
		body := string(getRes(t, "invite", tq(tk)).Body)
		if strings.Contains(strings.ReplaceAll(body, pubBase, ""), "http") {
			t.Fatalf("external reference in page for %q", tk)
		}
	}
}

func TestPublicURLMissing(t *testing.T) {
	st := publicEnv(t)
	tok, _ := mustInvite(t, st, "Office Mac", "bolt", "")
	setPublicURL(t, "")
	const msg = "This proxy has no public address set."
	if b := getRes(t, "invite", tq(tok)).Body; !strings.Contains(string(b), msg) {
		t.Fatalf("invite: %s", b)
	}
	for _, n := range []string{"setup.sh", "setup.ps1"} {
		if b := getRes(t, n, tq(tok)).Body; !strings.Contains(string(b), msg) || strings.Contains(string(b), "dvk_") {
			t.Fatalf("%s: %s", n, b)
		}
	}
	setPublicURL(t, pubBase)
	if !strings.Contains(string(getRes(t, "setup.sh", tq(tok)).Body), "dvk_") {
		t.Fatal("invite was consumed while no public address was set")
	}
}

func TestInvitePageCommands(t *testing.T) {
	st := publicEnv(t)
	tok, _ := mustInvite(t, st, "Office <b>Mac</b>", "bolt", "")
	body := string(getRes(t, "invite", tq(tok)).Body)
	if strings.Contains(body, "<b>Mac") || !strings.Contains(body, "&lt;b&gt;Mac") {
		t.Fatal("device name not escaped")
	}
	ps := `irm &#34;` + pubBase + resBase + `setup.ps1?token=` + tok + `&#34; | iex`
	sh := `bash &lt;(curl -fsSL &#34;` + pubBase + resBase + `setup.sh?token=` + tok + `&amp;platform=$(uname -s)&#34;)`
	for _, w := range []string{ps, sh, "view=1", `datetime="2026-12-06T10:30:00Z"`} {
		if !strings.Contains(body, w) {
			t.Errorf("page lacks %q", w)
		}
	}
}

func TestSetupShLowercasesPlatform(t *testing.T) {
	st := publicEnv(t)
	tok, _ := mustInvite(t, st, "Mac", "bolt", "")
	getRes(t, "setup.sh", tq(tok, "platform", "Darwin"))
	st.Read(func(s *State) {
		if len(s.Devices) != 1 || s.Devices[0].Platform != "darwin" {
			t.Fatalf("devices: %+v", s.Devices)
		}
	})
	tok2, _ := mustInvite(t, st, "Odd", "odd", "")
	getRes(t, "setup.sh", tq(tok2, "platform", "Plan9"))
	tok3, _ := mustInvite(t, st, "Win", "win", "")
	getRes(t, "setup.ps1", tq(tok3))
	st.Read(func(s *State) {
		if s.Devices[1].Platform != "unknown" || s.Devices[2].Platform != "windows" {
			t.Fatalf("devices: %+v", s.Devices)
		}
	})
}

func TestInvalidScriptShapes(t *testing.T) {
	publicEnv(t)
	ps := string(getRes(t, "setup.ps1", tq("nope")).Body)
	if !strings.Contains(ps, usedMsg) || !strings.HasPrefix(ps, "& {") {
		t.Fatalf("ps1: %s", ps)
	}
	for _, w := range strings.FieldsFunc(ps, func(r rune) bool { return !(r >= 'a' && r <= 'z') }) {
		if w == "exit" {
			t.Fatalf("ps1 invalid script has exit: %s", ps)
		}
	}
	sh := string(getRes(t, "setup.sh", tq("nope")).Body)
	if !strings.Contains(sh, usedMsg) || !strings.Contains(sh, ">&2") || !strings.Contains(sh, "exit 1") {
		t.Fatalf("sh: %s", sh)
	}
	if string(getRes(t, "setup.sh", nil).Body) != sh {
		t.Fatal("missing token differs")
	}
}

func TestReinviteRevokedGivesInvalidScript(t *testing.T) {
	st := publicEnv(t)
	tok, _ := mustInvite(t, st, "Mac", "bolt", "")
	getRes(t, "setup.sh", tq(tok))
	var devID string
	st.Read(func(s *State) { devID = s.Devices[0].ID })
	re, _ := mustInvite(t, st, "", "", devID)
	if err := st.Revoke(devID, t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"setup.sh", "setup.ps1"} {
		b := string(getRes(t, n, tq(re)).Body)
		if !strings.Contains(b, usedMsg) || strings.Contains(b, "dvk_") {
			t.Fatalf("%s: %s", n, b)
		}
	}
}

func TestPublicHeaders(t *testing.T) {
	st := publicEnv(t)
	tok, _ := mustInvite(t, st, "Mac", "bolt", "")
	check := func(name string, r mgmtResp, ct string) {
		t.Helper()
		for k, v := range map[string]string{
			"Content-Type": ct, "Cache-Control": "no-store",
			"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer",
		} {
			if got := strings.Join(r.Headers[strings.ToLower(k)], ","); got != v {
				t.Errorf("%s: %s = %q, want %q", name, k, got, v)
			}
		}
	}
	check("invite", getRes(t, "invite", tq(tok)), "text/html; charset=utf-8")
	check("invite-bad", getRes(t, "invite", tq("x")), "text/html; charset=utf-8")
	check("sh-view", getRes(t, "setup.sh", tq(tok, "view", "1")), "text/plain; charset=utf-8")
	check("ps1-bad", getRes(t, "setup.ps1", tq("x")), "text/plain; charset=utf-8")
	check("sh", getRes(t, "setup.sh", tq(tok)), "text/plain; charset=utf-8")
}

func TestUnknownResource404(t *testing.T) {
	publicEnv(t)
	for _, n := range []string{"nope", "devices/x"} {
		r := getRes(t, n, nil)
		if r.Status != 404 || string(r.Body) != "Not found" {
			t.Fatalf("%s: %d %s", n, r.Status, r.Body)
		}
	}
}
