package main

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"text/template"
)

// ScriptData fills a setup script. Every value is inserted through shq or
// psq, so even free text like DeviceName stays inert.
type ScriptData struct {
	PublicURL  string
	Key        string
	Command    string
	DeviceName string
	// StatuslineCommand is the status line command written into the device
	// settings. Left empty, renderSetupScript fills in the pinned default.
	StatuslineCommand string
}

//go:embed templates/setup.sh.tmpl templates/setup.ps1.tmpl
var scriptFS embed.FS

var scriptTemplates = template.Must(template.New("scripts").Funcs(template.FuncMap{
	"shq": shq,
	"psq": psq,
}).ParseFS(scriptFS, "templates/setup.sh.tmpl", "templates/setup.ps1.tmpl"))

// publicURLRe allows only URL characters that need no quoting in bash,
// PowerShell or a .cmd file (no quotes, spaces, %, backslash or backtick).
var publicURLRe = regexp.MustCompile(`^[A-Za-z0-9._~:/?#\[\]@!$&()*+,;=-]+$`)

// shq quotes s for bash: it wraps s in single quotes and writes each
// single quote inside s as quote, backslash, quote, quote.
func shq(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// psqQuotes doubles every character PowerShell treats as a single quote:
// the ASCII one and the curly U+2018 to U+201B.
var psqQuotes = strings.NewReplacer("'", "''",
	"‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛")

// psq quotes s for PowerShell: a verbatim single-quoted string with every
// single-quote character (including the curly ones PowerShell also accepts)
// doubled.
func psq(s string) string {
	return "'" + psqQuotes.Replace(s) + "'"
}

// renderSetupScript renders the bash ("sh") or PowerShell ("ps1") setup
// script. The output always uses LF line endings.
func renderSetupScript(kind string, data ScriptData) ([]byte, error) {
	var name string
	switch kind {
	case "sh":
		name = "setup.sh.tmpl"
	case "ps1":
		name = "setup.ps1.tmpl"
	default:
		return nil, fmt.Errorf("unknown script kind %q", kind)
	}
	if !commandRe.MatchString(data.Command) {
		return nil, ErrInvalidCommand
	}
	if err := checkPublicURL(data.PublicURL); err != nil {
		return nil, err
	}
	if data.StatuslineCommand == "" {
		data.StatuslineCommand = "npx -y cpa-statusline@" + statuslineVersion + " --device"
	}
	var b bytes.Buffer
	if err := scriptTemplates.ExecuteTemplate(&b, name, data); err != nil {
		return nil, err
	}
	return bytes.ReplaceAll(b.Bytes(), []byte("\r\n"), []byte("\n")), nil
}

func checkPublicURL(s string) error {
	if !publicURLRe.MatchString(s) {
		return errors.New("public address contains characters a setup script cannot use")
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("public address must be an http or https URL")
	}
	return nil
}
