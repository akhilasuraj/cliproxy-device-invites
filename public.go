package main

import (
	"bytes"
	"embed"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	msgInvalidPage = "This invite link isn't valid any more. Ask for a new one."
	msgInvalidRun  = "This invite was already used or has expired. Ask for a new link."
	msgNoPublic    = "This proxy has no public address set."
	msgSaveFailed  = "The proxy couldn't save the new device. Ask the owner to check the plugin's data folder."
	msgBadPublic   = "This proxy's public address can't be used in a setup script. Ask the owner to check the plugin settings."
	viewKey        = "dvk_WILL_BE_CREATED_WHEN_YOU_RUN_IT"
)

//go:embed templates/invite.html.tmpl templates/message.html.tmpl
var publicTemplateFS embed.FS

var publicTemplates = template.Must(template.ParseFS(publicTemplateFS, "templates/invite.html.tmpl", "templates/message.html.tmpl"))

// publicCSS follows the use-it-or-lose-it look: cream paper, pastel accents,
// glass cards, and a dark variant that follows the system setting.
const publicCSS = `
:root{color-scheme:light dark;--bg:#faf9f5;--bg-2:#f0eee8;--ink:#2d2a26;--muted:#6d6760;
--glass:rgb(255 255 255 / .62);--glass-strong:rgb(255 255 255 / .88);--line:rgb(45 42 38 / .12);--shadow:rgb(45 42 38 / .14);
--lavender:#c9b8ff;--mint:#a6ead0;--peach:#ffcfae;--pink:#ffb6ca;--sky:#b7dcff;--butter:#fff0a6;--btn-ink:#2d2a26;--focus:#2d2a26;--blob:.34}
@media (prefers-color-scheme:dark){:root{--bg:#1d1b18;--bg-2:#151412;--ink:#f6f4f1;--muted:#c9c3bb;
--glass:rgb(42 39 35 / .66);--glass-strong:rgb(46 42 38 / .9);--line:rgb(246 244 241 / .12);--shadow:rgb(0 0 0 / .42);
--lavender:#a898e0;--mint:#6fc7a4;--peach:#e3a27f;--pink:#e08ea4;--sky:#86afd8;--butter:#d6c46a;--btn-ink:#151412;--focus:#f6f4f1;--blob:.14}}
*{box-sizing:border-box}
html{background:var(--bg-2)}
body{margin:0;min-height:100dvh;color:var(--ink);background:linear-gradient(160deg,var(--bg),var(--bg-2));
font:16px/1.55 ui-rounded,"SF Pro Rounded","Nunito","Segoe UI Variable Text","Segoe UI",system-ui,sans-serif}
:focus-visible{outline:3px solid var(--focus);outline-offset:3px;border-radius:12px}
.blobs{position:fixed;inset:0;z-index:-1;overflow:clip;pointer-events:none}
.blobs i{position:absolute;border-radius:50%;filter:blur(36px);opacity:var(--blob)}
.blobs i:nth-child(1){width:300px;height:300px;background:var(--lavender);top:-80px;left:-60px}
.blobs i:nth-child(2){width:240px;height:240px;background:var(--mint);top:35%;right:-70px}
.blobs i:nth-child(3){width:200px;height:200px;background:var(--peach);bottom:-60px;left:20%}
main{max-width:680px;margin:0 auto;padding:16px 16px 40px}
.brand{display:flex;align-items:center;gap:12px;padding:12px 0 16px}
.logo{flex:none;width:36px;height:36px;border-radius:50%;
background:conic-gradient(from 200deg,var(--lavender),var(--pink),var(--peach),var(--mint),var(--sky),var(--lavender));
box-shadow:inset 0 -6px 12px rgb(0 0 0 / .08),0 6px 16px -6px var(--shadow)}
.name{font-weight:700;color:var(--muted)}
.card{background:var(--glass);border:1px solid var(--line);border-radius:28px;padding:20px;
-webkit-backdrop-filter:blur(18px) saturate(1.4);backdrop-filter:blur(18px) saturate(1.4);box-shadow:0 16px 40px -20px var(--shadow)}
h1{font-size:22px;line-height:1.25;margin:0 0 8px;letter-spacing:-.015em;overflow-wrap:anywhere}
h2{font-size:16px;margin:22px 0 8px;display:flex;align-items:center;gap:8px;flex-wrap:wrap}
p{margin:0 0 8px}
.lead,.note,.read{color:var(--muted)}
.note{font-size:14.5px}
.read{font-size:14px}
.read a{color:inherit;text-underline-offset:3px}
.msg{font-size:18px;margin:0;padding:8px 0}
.pill{font-size:12.5px;font-weight:700;padding:2px 10px;border-radius:999px;background:var(--lavender);color:#2d2a26}
.cmd{display:flex;gap:10px;align-items:stretch;flex-wrap:wrap}
.cmd code{flex:1 1 260px;min-width:0;padding:12px 14px;border-radius:18px;background:var(--glass-strong);
box-shadow:inset 0 0 0 1px var(--line);font:13.5px/1.5 ui-monospace,"Cascadia Mono",Consolas,monospace;overflow-wrap:anywhere;user-select:all}
.btn{appearance:none;border:0;cursor:pointer;font:inherit;font-weight:700;font-size:14px;min-height:44px;padding:8px 18px;border-radius:999px;
color:var(--btn-ink);background:linear-gradient(135deg,var(--lavender),var(--pink));box-shadow:inset 0 2px 0 rgb(255 255 255 / .45),0 8px 18px -8px var(--shadow)}
@media (prefers-reduced-motion:no-preference){.btn{transition:scale .2s ease-out}.btn:active{scale:.96}}
`

type messageData struct {
	CSS     template.CSS
	Message string
}

type inviteData struct {
	CSS                 template.CSS
	DeviceName, Command string
	Expires             string
	WinCmd, ShCmd       string
	WinView, ShView     string
}

func publicHeaders(contentType string) http.Header {
	return http.Header{
		"content-type":           []string{contentType},
		"cache-control":          []string{"no-store"},
		"x-content-type-options": []string{"nosniff"},
		"referrer-policy":        []string{"no-referrer"},
	}
}

func publicResp(status int, contentType string, body []byte) pluginapi.ManagementResponse {
	return pluginapi.ManagementResponse{StatusCode: status, Headers: publicHeaders(contentType), Body: body}
}

func publicError() pluginapi.ManagementResponse {
	return publicResp(500, "text/plain; charset=utf-8", []byte("Something went wrong."))
}

func messagePage(msg string) pluginapi.ManagementResponse {
	var b bytes.Buffer
	if err := publicTemplates.ExecuteTemplate(&b, "message.html.tmpl", messageData{CSS: template.CSS(publicCSS), Message: msg}); err != nil {
		return publicError()
	}
	return publicResp(200, "text/html; charset=utf-8", b.Bytes())
}

// failScript is a script that only prints msg. bash exits 1; PowerShell never
// exits, because irm | iex runs in the user's own window.
func failScript(kind, msg string) pluginapi.ManagementResponse {
	var s string
	if kind == "sh" {
		s = "#!/usr/bin/env bash\nprintf '%s\\n' " + shq(msg) + " >&2\nexit 1\n"
	} else {
		s = "& {\n    Write-Host " + psq(msg) + "\n}\n"
	}
	return publicResp(200, "text/plain; charset=utf-8", []byte(s))
}

// handlePublic serves the unauthenticated resources under the plugin prefix.
// ok is false for names this file doesn't own.
func handlePublic(req pluginapi.ManagementRequest) (resp pluginapi.ManagementResponse, ok bool) {
	name := strings.TrimPrefix(req.Path, resourcePrefix+"/")
	base := loadedConfig().publicBase()
	token := req.Query.Get("token")
	switch name {
	case "invite":
		return invitePage(base, token), true
	case "setup.sh", "setup.ps1":
		return serveScript(req, strings.TrimPrefix(name, "setup."), base, token), true
	case "usage":
		return serveDeviceUsage(req, authNow()), true
	}
	return pluginapi.ManagementResponse{}, false
}

func invitePage(base, token string) pluginapi.ManagementResponse {
	if base == "" {
		return messagePage(msgNoPublic)
	}
	inv, err := currentStore().PeekInvite(token, authNow())
	if err != nil || token == "" {
		return messagePage(msgInvalidPage)
	}
	link := base + resourcePrefix + "/"
	q := "?token=" + url.QueryEscape(token)
	d := inviteData{
		CSS: template.CSS(publicCSS), DeviceName: inv.Name, Command: inv.Command,
		Expires: inv.ExpiresAt.UTC().Format(time.RFC3339),
		WinCmd:  `irm "` + link + "setup.ps1" + q + `" | iex`,
		ShCmd:   `bash <(curl -fsSL "` + link + "setup.sh" + q + `&platform=$(uname -s)")`,
		WinView: link + "setup.ps1" + q + "&view=1",
		ShView:  link + "setup.sh" + q + "&view=1",
	}
	var b bytes.Buffer
	if err := publicTemplates.ExecuteTemplate(&b, "invite.html.tmpl", d); err != nil {
		return publicError()
	}
	return publicResp(200, "text/html; charset=utf-8", b.Bytes())
}

func serveScript(req pluginapi.ManagementRequest, kind, base, token string) pluginapi.ManagementResponse {
	if base == "" {
		return failScript(kind, msgNoPublic)
	}
	if checkPublicURL(base) != nil {
		return failScript(kind, msgBadPublic)
	}
	if token == "" {
		return failScript(kind, msgInvalidRun)
	}
	st := currentStore()
	now := authNow()
	var data ScriptData
	if req.Query.Get("view") == "1" {
		inv, err := st.PeekInvite(token, now)
		if err != nil {
			return failScript(kind, msgInvalidRun)
		}
		data = ScriptData{PublicURL: base, Key: viewKey, Command: inv.Command, DeviceName: inv.Name}
	} else {
		platform := "windows"
		if kind == "sh" {
			platform = strings.ToLower(req.Query.Get("platform"))
		}
		dev, key, err := st.Redeem(token, platform, now)
		switch {
		case err == nil:
		case errors.Is(err, ErrInviteUnknown), errors.Is(err, ErrInviteUsed), errors.Is(err, ErrInviteExpired),
			errors.Is(err, ErrDeviceUnknown), errors.Is(err, ErrDeviceRevoked):
			return failScript(kind, msgInvalidRun)
		default:
			return failScript(kind, msgSaveFailed)
		}
		data = ScriptData{PublicURL: base, Key: key, Command: dev.Command, DeviceName: dev.Name}
	}
	script, err := renderSetupScript(kind, data)
	if err != nil {
		return failScript(kind, msgSaveFailed)
	}
	return publicResp(200, "text/plain; charset=utf-8", script)
}
