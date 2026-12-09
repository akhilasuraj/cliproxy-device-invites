package main

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func tp(t time.Time) *time.Time { return &t }

// pageFixture covers every status: an active, a waiting and a revoked device,
// plus a pending, a used, an expired and a cancelled invite.
func pageFixture(now time.Time) *State {
	day := now.Local().Format(dayLayout)
	return &State{
		Devices: []Device{
			{ID: "dev_active", Name: "Ubuntu ThinkPad", Command: "bolt", Platform: "linux", KeyHash: "keyhash-active-secret",
				CreatedAt: now.Add(-48 * time.Hour), FirstUsedAt: tp(now.Add(-47 * time.Hour)), LastUsedAt: tp(now.Add(-2 * time.Minute))},
			{ID: "dev_wait", Name: "Office Mac", Command: "zap", Platform: "darwin", KeyHash: "keyhash-wait-secret",
				CreatedAt: now.Add(-time.Hour)},
			{ID: "dev_gone", Name: "Old Windows laptop", Command: "bolt", Platform: "windows", KeyHash: "keyhash-gone-secret",
				CreatedAt: now.Add(-300 * time.Hour), FirstUsedAt: tp(now.Add(-290 * time.Hour)), LastUsedAt: tp(now.Add(-280 * time.Hour)), RevokedAt: tp(now.Add(-24 * time.Hour))},
		},
		Invites: []Invite{
			{ID: "inv_pending", TokenHash: "tokenhash-pending-secret", Name: "Work laptop", Command: "bolt", CreatedAt: now.Add(-6 * time.Minute), ExpiresAt: now.Add(24 * time.Minute)},
			{ID: "inv_reinv", TokenHash: "tokenhash-reinv-secret", Name: "Ubuntu ThinkPad", Command: "bolt", DeviceID: "dev_active", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(29 * time.Minute)},
			{ID: "inv_used", TokenHash: "tokenhash-used-secret", Name: "Office Mac", Command: "zap", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(-30 * time.Minute), UsedAt: tp(now.Add(-time.Hour + time.Minute))},
			{ID: "inv_expired", TokenHash: "tokenhash-expired-secret", Name: "Kitchen PC", Command: "bolt", CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(-90 * time.Minute)},
			{ID: "inv_cancel", TokenHash: "tokenhash-cancel-secret", Name: "Cancelled Box", Command: "bolt", CreatedAt: now.Add(-3 * time.Minute), ExpiresAt: now.Add(27 * time.Minute), CanceledAt: tp(now.Add(-2 * time.Minute))},
		},
		Usage: map[string]map[string]*DayUsage{
			"dev_active": {day: {Requests: 10, Input: 1_500_000, Output: 600_000, ByAuth: map[string]int64{"auth-b": 9, "auth-a": 1}}},
			"dev_wait":   {day: {Requests: 2, Input: 500_000, Output: 25_000}},
		},
		Labels: map[string]string{"auth-a": "A", "auth-b": "B"},
	}
}

func stubAccounts(t *testing.T, m map[string]string) {
	t.Helper()
	old := listAuthAccounts
	listAuthAccounts = func() (map[string]string, error) { return m, nil }
	t.Cleanup(func() { listAuthAccounts = old })
}

func renderFixture(t *testing.T, publicURL string) string {
	t.Helper()
	stubAccounts(t, map[string]string{"auth-a": "a@example.com", "auth-b": "b@example.com"})
	now := time.Now()
	return string(renderPage(pageFixture(now), pluginConfig{PublicURL: publicURL}, now))
}

func TestShellLeaksNothing(t *testing.T) {
	s := setupStore(t)
	enroll(t, s, "Private Laptop")
	s.Touch(func(st *State) { labelFor(st, "auth-p") })
	stubAccounts(t, map[string]string{"auth-p": "private@example.com"})
	setPublicURL(t, "https://claude.example.com")

	r := getRes(t, "devices", nil)
	if r.Status != 200 {
		t.Fatalf("status %d %s", r.Status, r.Body)
	}
	for k, v := range map[string]string{
		"content-type": "text/html; charset=utf-8", "cache-control": "no-store",
		"x-content-type-options": "nosniff", "referrer-policy": "no-referrer",
	} {
		if got := hdr(r.Headers, k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	shell := string(r.Body)
	for _, private := range []string{"Private Laptop", "private@example.com", "claude.example.com", "dev_"} {
		if strings.Contains(shell, private) {
			t.Errorf("the shell leaks %q", private)
		}
	}
	for _, want := range []string{`id="keyform"`, "/v0/management/device-invites/page", "devinv-key", "devinv-panel-key-refused", "cli-proxy-auth"} {
		if !strings.Contains(shell, want) {
			t.Errorf("the shell lacks %q", want)
		}
	}
	// The authenticated page does carry them, so the check above means something.
	page := string(callMgmt(t, "GET", mp+"page", "").Body)
	for _, want := range []string{"Private Laptop", "private@example.com"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

func TestPageHasFourTabs(t *testing.T) {
	page := renderFixture(t, "https://claude.example.com")
	var got []string
	for _, m := range regexp.MustCompile(`<button[^>]*role="tab"[^>]*>([^<]+)</button>`).FindAllStringSubmatch(page, -1) {
		got = append(got, m[1])
	}
	if strings.Join(got, ",") != "Devices,Invite,Tunnel,About" {
		t.Fatalf("tabs %v", got)
	}
	for _, v := range []string{"devices", "invite", "tunnel", "about"} {
		if !strings.Contains(page, `data-view="`+v+`"`) {
			t.Errorf("no view %s", v)
		}
	}
}

func TestPageNoExternalRequests(t *testing.T) {
	const pub = "https://claude.example.com"
	page := renderFixture(t, pub+"/")
	rest := strings.ReplaceAll(page, pub, "")
	shell := string(renderShell())
	for name, s := range map[string]string{"page": rest, "shell": shell} {
		for _, bad := range []string{"http://", "https://", "//fonts.", "@import"} {
			if i := strings.Index(s, bad); i >= 0 {
				t.Errorf("%s has %q near %q", name, bad, s[max(0, i-40):min(len(s), i+60)])
			}
		}
	}
	if !strings.Contains(page, pub) {
		t.Error("the public address is not shown")
	}
}

func TestPageStatusTerms(t *testing.T) {
	page := renderFixture(t, "https://claude.example.com")
	for _, term := range []string{"Waiting for first use", "Active", "Revoked", "Expired", "Used"} {
		if !regexp.MustCompile(`<span class="pill[^"]*"[^>]*>` + term + `</span>`).MatchString(page) {
			t.Errorf("no %q status pill", term)
		}
	}
	for _, secret := range []string{"keyhash-", "tokenhash-"} {
		if strings.Contains(page, secret) {
			t.Errorf("the page shows a stored hash (%s)", secret)
		}
	}
	// Pending: the open and the re-invite. Not the used, expired or cancelled ones.
	pending := section(t, page, `id="pending"`)
	for _, want := range []string{`data-id="inv_pending"`, `data-id="inv_reinv"`, "Work laptop", "Re-invite"} {
		if !strings.Contains(pending, want) {
			t.Errorf("pending lacks %q", want)
		}
	}
	for _, not := range []string{"inv_used", "inv_expired", "inv_cancel", "Cancelled Box"} {
		if strings.Contains(pending, not) {
			t.Errorf("pending has %q", not)
		}
	}
	if strings.Contains(page, "Cancelled Box") {
		t.Error("a cancelled invite is listed")
	}
}

// section returns the HTML from the element with attr up to the end of its section.
func section(t *testing.T, page, attr string) string {
	t.Helper()
	i := strings.Index(page, attr)
	if i < 0 {
		t.Fatalf("no %s", attr)
	}
	j := strings.Index(page[i:], "</section>")
	if j < 0 {
		t.Fatalf("%s is not closed", attr)
	}
	return page[i : i+j]
}

func createButton(t *testing.T, page string) string {
	t.Helper()
	m := regexp.MustCompile(`<button[^>]*id="create-link"[^>]*>`).FindString(page)
	if m == "" {
		t.Fatal("no create-link button")
	}
	return m
}

func TestPageDisablesInviteWithoutPublicURL(t *testing.T) {
	const msg = "Set the public address in the plugin settings first."
	page := renderFixture(t, "")
	if b := createButton(t, page); !strings.Contains(b, " disabled") {
		t.Errorf("create link enabled without a public address: %s", b)
	}
	if !strings.Contains(page, msg) {
		t.Error("no explanation")
	}
	page = renderFixture(t, "https://claude.example.com")
	if b := createButton(t, page); strings.Contains(b, " disabled") {
		t.Errorf("create link disabled with a public address: %s", b)
	}
	if strings.Contains(page, msg) {
		t.Error("explanation shown with a public address")
	}
}

func TestPageDeviceRows(t *testing.T) {
	page := renderFixture(t, "https://claude.example.com")
	for _, want := range []string{
		"bolt · Linux · mostly on B", "zap · macOS", "bolt · Windows",
		"2.1M", "525k", `style="width:100%"`, `style="width:25%"`,
		`data-revoke="dev_active"`, `data-reinvite="dev_active"`,
		"a@example.com", "b@example.com",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(page, `data-revoke="dev_gone"`) || strings.Contains(page, `data-reinvite="dev_gone"`) {
		t.Error("a revoked device offers actions")
	}
	if strings.Contains(page, "zap · macOS · mostly on") {
		t.Error("mostly-on shown without account data")
	}
}

func TestPageEscapes(t *testing.T) {
	stubAccounts(t, map[string]string{"auth-x": `<b>x</b>@example.com`})
	now := time.Now()
	st := &State{
		Devices: []Device{{ID: `dev_"x`, Name: `<script>alert(1)</script>`, Command: "bolt", CreatedAt: now}},
		Invites: []Invite{{ID: "inv_1", Name: `"><img src=x>`, Command: "bolt", CreatedAt: now, ExpiresAt: now.Add(time.Minute)}},
		Labels:  map[string]string{"auth-x": "A"},
	}
	page := string(renderPage(st, pluginConfig{PublicURL: "https://claude.example.com"}, now))
	for _, bad := range []string{"<script>alert(1)", `"><img`, "<b>x</b>", `"dev_"x"`} {
		if strings.Contains(page, bad) {
			t.Errorf("unescaped %q", bad)
		}
	}
}

func TestCompactTokens(t *testing.T) {
	for n, want := range map[int64]string{
		0: "0", 999: "999", 1000: "1k", 1234: "1.2k", 12_345: "12.3k", 840_000: "840k",
		999_960: "1M", 2_100_000: "2.1M", 4_500_000: "4.5M", 123_400_000: "123M", 2_000_000_000: "2B",
	} {
		if got := compactTokens(n); got != want {
			t.Errorf("compactTokens(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestPageRouteBuildsLegendOutsideLock(t *testing.T) {
	s := setupStore(t)
	enroll(t, s, "Laptop")
	s.Touch(func(st *State) { labelFor(st, "auth-a") })
	called := false
	old := listAuthAccounts
	t.Cleanup(func() { listAuthAccounts = old })
	listAuthAccounts = func() (map[string]string, error) {
		called = true
		done := make(chan struct{})
		go func() { s.Read(func(*State) {}); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("the store is locked while the host is asked for accounts")
		}
		return map[string]string{"auth-a": "a@example.com"}, nil
	}
	r := callMgmt(t, "GET", mp+"page", "")
	if r.Status != 200 || !called || !strings.Contains(string(r.Body), "a@example.com") {
		t.Fatalf("status %d called %v", r.Status, called)
	}
}

func revokedFixture(names ...string) *State {
	now := time.Now()
	st := &State{Devices: []Device{{ID: "dev_live", Name: "Live Box", Command: "bolt", KeyHash: "k0", CreatedAt: now}}}
	for i, n := range names {
		st.Devices = append(st.Devices, Device{ID: "dev_r" + string(rune('a'+i)), Name: n, Command: "bolt", KeyHash: "kr" + n,
			CreatedAt: now.Add(-time.Hour), RevokedAt: tp(now.Add(-time.Minute))})
	}
	return st
}

func renderRevoked(t *testing.T, names ...string) string {
	t.Helper()
	stubAccounts(t, map[string]string{})
	now := time.Now()
	return string(renderPage(revokedFixture(names...), pluginConfig{}, now))
}

func rowFor(t *testing.T, page, name string) string {
	t.Helper()
	for _, row := range strings.Split(page, "<tr")[1:] {
		if strings.Contains(row, `<span class="name">`+name+`</span>`) {
			return row[:strings.Index(row, "</tr>")]
		}
	}
	t.Fatalf("no row for %s", name)
	return ""
}

func TestRevokedRowHasDelete(t *testing.T) {
	page := renderRevoked(t, "Old Mac")
	row := rowFor(t, page, "Old Mac")
	if !strings.Contains(row, `data-delete="dev_ra" data-name="Old Mac"`) {
		t.Errorf("revoked row lacks the Delete button: %s", row)
	}
	if strings.Contains(row, "data-revoke") || strings.Contains(row, "data-reinvite") {
		t.Errorf("revoked row still has Revoke or Re-invite")
	}
	if live := rowFor(t, page, "Live Box"); strings.Contains(live, "data-delete") {
		t.Errorf("active row has a Delete button")
	}
}

func TestDeleteAllLinkThreshold(t *testing.T) {
	one := renderRevoked(t, "Old Mac")
	if strings.Contains(one, "data-delete-revoked data-count") {
		t.Errorf("Delete all revoked shows with one revoked device")
	}
	two := renderRevoked(t, "Old Mac", "Old PC")
	if !strings.Contains(two, "data-delete-revoked data-count") || !strings.Contains(two, `data-count="2"`) {
		t.Errorf("Delete all revoked missing or wrong count with two revoked devices")
	}
	if !strings.Contains(two, " · 2 revoked</div>") {
		t.Errorf("counts text changed")
	}
}

func TestDeleteConfirmCopy(t *testing.T) {
	page := renderRevoked(t, "Old Mac")
	for _, want := range []string{
		`confirm('Delete "'+dl.dataset.name+'"? Its usage history is removed too. This can\'t be undone.')`,
		`confirm('Delete '+da.dataset.count+' revoked devices? Their usage history is removed too. This can\'t be undone.')`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page JS lacks %s", want)
		}
	}
}
