package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"
)

// The tests in this file run the rendered setup scripts in real shells.
// They never touch the real home folder, profile or user PATH: bash runs
// with a temporary HOME, and pwsh runs with temporary APPDATA, LOCALAPPDATA
// and USERPROFILE plus the DEVICE_INVITES_TEST_* hooks.

const testKey = "dvk_testkeyAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// nastyName must render inertly in both scripts.
const nastyName = `Bob's "laptop" $(rm -rf ~) ` + "`whoami`" + ` ’x‘ ${HOME} %PATH%`

const refuseMsg = "A command named bolt already exists on this computer. Ask for an invite with a different command name."

// ---------- rendering ----------

func TestShqPsq(t *testing.T) {
	if got := shq(`it's`); got != `'it'\''s'` {
		t.Errorf("shq = %s", got)
	}
	if got := psq(`it's`); got != `'it''s'` {
		t.Errorf("psq = %s", got)
	}
	if got := psq("a’b‘c‚d‛e"); got != "'a’’b‘‘c‚‚d‛‛e'" {
		t.Errorf("psq curly = %s", got)
	}
}

func TestRenderRejectsBadInput(t *testing.T) {
	ok := ScriptData{PublicURL: "https://x.example.com", Key: testKey, Command: "bolt", DeviceName: "Laptop"}
	if _, err := renderSetupScript("bat", ok); err == nil {
		t.Error("unknown kind accepted")
	}
	for _, c := range []string{"", "Bolt", "bo lt", "1bolt", "bolt;rm", strings.Repeat("a", 33)} {
		d := ok
		d.Command = c
		if _, err := renderSetupScript("sh", d); err == nil {
			t.Errorf("command %q accepted", c)
		}
	}
	for _, u := range []string{"", "ftp://x.example.com", "https://x.example.com/a'b", `https://x"y`, "https://x y", "https://x\n.example.com", "https://x%41", "https://x`y", `https://x\y`} {
		d := ok
		d.PublicURL = u
		if _, err := renderSetupScript("ps1", d); err == nil {
			t.Errorf("url %q accepted", u)
		}
	}
	for _, kind := range []string{"sh", "ps1"} {
		out, err := renderSetupScript(kind, ok)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "\r") {
			t.Errorf("%s output contains CR", kind)
		}
		if !strings.Contains(string(out), "(device-invites) >>>") || !strings.Contains(string(out), "(device-invites) <<<") {
			t.Errorf("%s missing marker text", kind)
		}
	}
}

// ---------- shell helpers ----------

func findBash(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("DEVICE_INVITES_BASH"); p != "" {
		return p
	}
	if runtime.GOOS == "windows" {
		p := `C:\Program Files\Git\bin\bash.exe`
		if _, err := os.Stat(p); err == nil {
			return p
		}
		t.Skip("Git Bash not found; set DEVICE_INVITES_BASH")
	}
	p, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}
	return p
}

// posix converts a Windows path to the /c/... form Git Bash understands.
func posix(p string) string {
	if runtime.GOOS != "windows" {
		return p
	}
	p = filepath.ToSlash(p)
	if len(p) >= 2 && p[1] == ':' {
		p = "/" + strings.ToLower(p[:1]) + p[2:]
	}
	return p
}

// cleanEnv is the test process environment without the variables the device
// command sets, so a developer's own Claude Code setup cannot leak in.
func cleanEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(strings.ToUpper(k), "ANTHROPIC_") || strings.EqualFold(k, "CLAUDE_CONFIG_DIR") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func modelsServer(t *testing.T, keys ...string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, key := range keys {
			if r.URL.Path == "/v1/models" && r.Header.Get("x-api-key") == key {
				w.Write([]byte(`{"data":[]}`))
				return
			}
		}
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	return srv
}

type bashEnv struct {
	bash  string
	home  string // native path
	bin   string // native path of stub bin dir
	work  string // native working dir
	shell string
}

func newBashEnv(t *testing.T) *bashEnv {
	t.Helper()
	b := &bashEnv{bash: findBash(t), home: t.TempDir(), bin: t.TempDir(), work: t.TempDir(), shell: "/bin/bash"}
	// Stub claude prints what it receives, so tests can check the function.
	writeExe(t, filepath.Join(b.bin, "claude"), "#!/bin/sh\n"+
		`echo "stub-claude URL=$ANTHROPIC_BASE_URL TOKEN=$ANTHROPIC_AUTH_TOKEN DIR=$CLAUDE_CONFIG_DIR ARGS=$*"`+"\n")
	// A default node that is "not installed", so a real node in /usr/bin or
	// /usr/local/bin cannot leak in. stubNode overwrites it.
	writeExe(t, filepath.Join(b.bin, "node"), "#!/bin/sh\nexit 127\n")
	return b
}

func writeExe(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

// run executes a bash command line with the sandboxed HOME and PATH.
func (b *bashEnv) run(t *testing.T, command string) (string, int) {
	t.Helper()
	wrapper := `export HOME="$DI_HOME" PATH="$DI_PATH" SHELL="$DI_SHELL"; ` + command
	cmd := exec.Command(b.bash, "-c", wrapper)
	cmd.Dir = b.work
	pathList := posix(b.bin) + ":/usr/bin:/bin:/mingw64/bin:/usr/local/bin"
	if runtime.GOOS == "windows" {
		// Some Git for Windows installs (such as CI runners) ship no curl in
		// /mingw64/bin; Windows has its own in System32.
		pathList += ":" + posix(filepath.Join(os.Getenv("SystemRoot"), "System32"))
	}
	cmd.Env = append(cleanEnv(),
		"DI_HOME="+posix(b.home), "DI_PATH="+pathList, "DI_SHELL="+b.shell,
		"NO_PROXY=*", "no_proxy=*", "HTTP_PROXY=", "HTTPS_PROXY=", "http_proxy=", "https_proxy=")
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("run bash: %v", err)
		}
		code = ee.ExitCode()
	}
	return string(out), code
}

// install renders the bash script and runs it.
func (b *bashEnv) install(t *testing.T, d ScriptData) (string, int) {
	t.Helper()
	script, err := renderSetupScript("sh", d)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "setup.sh")
	if err := os.WriteFile(p, script, 0o644); err != nil {
		t.Fatal(err)
	}
	return b.run(t, `bash "`+posix(p)+`"`)
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

const beginMark = "# >>> bolt (device-invites) >>>"
const endMark = "# <<< bolt (device-invites) <<<"

// splitBlock returns the text before the block, the block, and the text after it.
func splitBlock(t *testing.T, s string) (before, block, after string) {
	t.Helper()
	if n := strings.Count(s, beginMark); n != 1 {
		t.Fatalf("want exactly 1 begin marker, got %d in:\n%s", n, s)
	}
	if n := strings.Count(s, endMark); n != 1 {
		t.Fatalf("want exactly 1 end marker, got %d", n)
	}
	i := strings.Index(s, beginMark)
	j := strings.Index(s, endMark) + len(endMark)
	return s[:i], s[i:j], s[j:]
}

func data(url string) ScriptData {
	return ScriptData{PublicURL: url, Key: testKey, Command: "bolt", DeviceName: "Test laptop"}
}

// ---------- bash ----------

func TestBashScriptSyntax(t *testing.T) {
	bash := findBash(t)
	d := data("https://x.example.com")
	d.DeviceName = nastyName
	script, err := renderSetupScript("sh", d)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "setup.sh")
	os.WriteFile(p, script, 0o644)
	out, err := exec.Command(bash, "-n", posix(p)).CombinedOutput()
	if err != nil {
		t.Fatalf("bash -n: %v\n%s", err, out)
	}
}

func TestBashFreshInstall(t *testing.T) {
	b := newBashEnv(t)
	srv := modelsServer(t, testKey)
	out, code := b.install(t, data(srv.URL))
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if !strings.Contains(out, "SUCCESS. Open a new terminal and type: bolt") {
		t.Errorf("no SUCCESS:\n%s", out)
	}
	keyPath := filepath.Join(b.home, ".config", "bolt", "key")
	if got := readFile(t, keyPath); got != testKey {
		t.Errorf("key file = %q", got)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(keyPath)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("key mode = %v", fi.Mode().Perm())
		}
	}
	if got := readFile(t, filepath.Join(b.home, ".claude-bolt", "bolt-settings.json")); strings.TrimSpace(got) != "{}" {
		t.Errorf("settings = %q", got)
	}
	rc := readFile(t, filepath.Join(b.home, ".bashrc"))
	_, block, _ := splitBlock(t, rc)
	if strings.Contains(rc, testKey) {
		t.Error("key written into .bashrc")
	}
	if !strings.Contains(block, "bolt()") {
		t.Errorf("block lacks function:\n%s", block)
	}
	if exists(filepath.Join(b.home, ".zshrc")) {
		t.Error(".zshrc created although SHELL is bash")
	}
}

func TestBashFunctionRunsClaude(t *testing.T) {
	b := newBashEnv(t)
	srv := modelsServer(t, testKey)
	if out, code := b.install(t, data(srv.URL)); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	out, code := b.run(t, `. "$HOME/.bashrc"; bolt --foo "a b"; echo "after=[${ANTHROPIC_BASE_URL-unset}][${ANTHROPIC_AUTH_TOKEN-unset}]"`)
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	h := posix(b.home)
	want := "stub-claude URL=" + srv.URL + " TOKEN=" + testKey + " DIR=" + h + "/.claude-bolt ARGS=--settings " + h + "/.claude-bolt/bolt-settings.json --foo a b"
	if !strings.Contains(out, want) {
		t.Errorf("want %q in:\n%s", want, out)
	}
	if !strings.Contains(out, "after=[unset][unset]") {
		t.Errorf("function leaked variables into the shell:\n%s", out)
	}
}

const userRC = "# my settings\nexport FOO=1\nalias ll='ls -l'\nbolter() { echo hi; }\n"

func TestBashRerunIdempotent(t *testing.T) {
	b := newBashEnv(t)
	srv := modelsServer(t, testKey, testKey+"2")
	rcPath := filepath.Join(b.home, ".bashrc")
	os.WriteFile(rcPath, []byte(userRC), 0o644)
	if out, code := b.install(t, data(srv.URL)); code != 0 {
		t.Fatalf("first run exit %d:\n%s", code, out)
	}
	first := readFile(t, rcPath)
	// Lines after the block must survive a rerun too.
	os.WriteFile(rcPath, []byte(first+"export AFTER=1\n"), 0o644)

	d := data(srv.URL)
	d.Key = testKey + "2" // re-invite: new key replaces the old one
	if out, code := b.install(t, d); code != 0 || !strings.Contains(out, "SUCCESS") {
		t.Fatalf("second run exit %d:\n%s", code, out)
	}
	rc := readFile(t, rcPath)
	before, _, after := splitBlock(t, rc)
	if before != userRC {
		t.Errorf("text before block changed:\n%q", before)
	}
	if after != "\nexport AFTER=1\n" {
		t.Errorf("text after block changed: %q", after)
	}
	if got := readFile(t, filepath.Join(b.home, ".config", "bolt", "key")); got != d.Key {
		t.Errorf("key not replaced: %q", got)
	}
}

func TestBashZshrcOnly(t *testing.T) {
	b := newBashEnv(t)
	srv := modelsServer(t, testKey)
	os.WriteFile(filepath.Join(b.home, ".zshrc"), []byte(userRC), 0o644)
	if out, code := b.install(t, data(srv.URL)); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	before, _, _ := splitBlock(t, readFile(t, filepath.Join(b.home, ".zshrc")))
	if before != userRC {
		t.Errorf("zshrc user text changed: %q", before)
	}
	// SHELL is bash here, so bash's startup file is created as well.
	splitBlock(t, readFile(t, filepath.Join(b.home, ".bashrc")))
}

// A zsh user (macOS default) with an old ~/.bashrc and no ~/.zshrc must get
// the block in ~/.zshrc too, or zsh never sees the command.
func TestBashZshUserWithOnlyBashrc(t *testing.T) {
	b := newBashEnv(t)
	b.shell = "/bin/zsh"
	srv := modelsServer(t, testKey)
	os.WriteFile(filepath.Join(b.home, ".bashrc"), []byte(userRC), 0o644)
	if out, code := b.install(t, data(srv.URL)); code != 0 || !strings.Contains(out, "SUCCESS") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	before, _, _ := splitBlock(t, readFile(t, filepath.Join(b.home, ".bashrc")))
	if before != userRC {
		t.Errorf("bashrc user text changed: %q", before)
	}
	before, _, after := splitBlock(t, readFile(t, filepath.Join(b.home, ".zshrc")))
	if before != "" || after != "\n" {
		t.Errorf("new zshrc = %q ... %q", before, after)
	}
}

func TestBashRefusesReversedMarkers(t *testing.T) {
	for _, rc := range []string{
		"export A=1\n" + endMark + "\nold\n" + beginMark + "\nexport B=2\n",
		"export A=1\n" + beginMark + "\nold\n",
		beginMark + "\nx\n" + endMark + "\n" + beginMark + "\ny\n" + endMark + "\n",
	} {
		b := newBashEnv(t)
		srv := modelsServer(t, testKey)
		rcPath := filepath.Join(b.home, ".bashrc")
		os.WriteFile(rcPath, []byte(rc), 0o644)
		beforeTree := listTree(t, b.home)
		out, code := b.install(t, data(srv.URL))
		if code == 0 || !strings.Contains(out, "marker lines") {
			t.Errorf("rc %q: exit %d:\n%s", rc, code, out)
		}
		if readFile(t, rcPath) != rc {
			t.Errorf("rc %q changed", rc)
		}
		if got := listTree(t, b.home); strings.Join(got, "\n") != strings.Join(beforeTree, "\n") {
			t.Errorf("rc %q: files written: %v", rc, got)
		}
	}
}

// Appending to a CRLF file without a final newline keeps every existing byte,
// and a rerun (replace path) leaves the whole file byte-identical.
func TestBashCRLFNoTrailingNewline(t *testing.T) {
	b := newBashEnv(t)
	srv := modelsServer(t, testKey)
	rcPath := filepath.Join(b.home, ".bashrc")
	user := "export A=1\r\nalias ll='ls -l'\r\nexport B=2"
	os.WriteFile(rcPath, []byte(user), 0o644)
	if out, code := b.install(t, data(srv.URL)); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	first := readFile(t, rcPath)
	before, _, after := splitBlock(t, first)
	if before != user+"\n" || after != "\n" {
		t.Errorf("append changed user bytes: before=%q after=%q", before, after)
	}
	if out, code := b.install(t, data(srv.URL)); code != 0 {
		t.Fatalf("rerun exit %d:\n%s", code, out)
	}
	if got := readFile(t, rcPath); got != first {
		t.Errorf("rerun changed the file:\n%q\n%q", first, got)
	}
}

// Replacing a block keeps CRLF block lines CRLF and keeps a missing final newline missing.
func TestBashReplaceKeepsLineEndings(t *testing.T) {
	b := newBashEnv(t)
	srv := modelsServer(t, testKey)
	rcPath := filepath.Join(b.home, ".bashrc")
	rc := "export A=1\r\n" + beginMark + "\r\nold line\r\n" + endMark + "\r\nexport B=2"
	os.WriteFile(rcPath, []byte(rc), 0o644)
	if out, code := b.install(t, data(srv.URL)); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	before, block, after := splitBlock(t, readFile(t, rcPath))
	if before != "export A=1\r\n" || after != "\r\nexport B=2" {
		t.Errorf("before=%q after=%q", before, after)
	}
	if strings.Contains(block, "old line") || !strings.Contains(block, "bolt() {") {
		t.Errorf("block not replaced: %q", block)
	}
	if strings.Count(block, "\r\n") != 2 || strings.Count(block, "\n") != 2 {
		t.Errorf("block line endings not CRLF: %q", block)
	}
}

func TestBashCreatesZshrcForZshUsers(t *testing.T) {
	b := newBashEnv(t)
	b.shell = "/bin/zsh"
	srv := modelsServer(t, testKey)
	if out, code := b.install(t, data(srv.URL)); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	splitBlock(t, readFile(t, filepath.Join(b.home, ".zshrc")))
	if exists(filepath.Join(b.home, ".bashrc")) {
		t.Error(".bashrc created for a zsh user")
	}
}

func listTree(t *testing.T, root string) []string {
	var names []string
	filepath.Walk(root, func(p string, _ os.FileInfo, _ error) error {
		names = append(names, p)
		return nil
	})
	return names
}

func TestBashRefusesExistingCommand(t *testing.T) {
	b := newBashEnv(t)
	writeExe(t, filepath.Join(b.bin, "bolt"), "#!/bin/sh\necho other bolt\n")
	srv := modelsServer(t, testKey)
	beforeTree := listTree(t, b.home)
	out, code := b.install(t, data(srv.URL))
	if code != 2 {
		t.Fatalf("exit %d, want 2:\n%s", code, out)
	}
	if !strings.Contains(out, refuseMsg) {
		t.Errorf("missing refusal message:\n%s", out)
	}
	if got := listTree(t, b.home); strings.Join(got, "\n") != strings.Join(beforeTree, "\n") {
		t.Errorf("files written on refusal: %v", got)
	}
}

func TestBashRefusesRcDefinition(t *testing.T) {
	for _, def := range []string{"alias bolt='echo x'\n", "  bolt() { echo x; }\n", "function bolt {\n echo x\n}\n", "bolt () { :; }\n"} {
		b := newBashEnv(t)
		srv := modelsServer(t, testKey)
		rcPath := filepath.Join(b.home, ".bashrc")
		os.WriteFile(rcPath, []byte(def), 0o644)
		out, code := b.install(t, data(srv.URL))
		if code != 2 || !strings.Contains(out, refuseMsg) {
			t.Errorf("def %q: exit %d:\n%s", def, code, out)
		}
		if readFile(t, rcPath) != def {
			t.Errorf("def %q: rc changed", def)
		}
		if exists(filepath.Join(b.home, ".config")) {
			t.Errorf("def %q: key dir written", def)
		}
	}
}

func TestBashRerunWithMarkerIgnoresCollision(t *testing.T) {
	b := newBashEnv(t)
	srv := modelsServer(t, testKey)
	if out, code := b.install(t, data(srv.URL)); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	// Even if something now answers to "bolt" on PATH, our own marker means rerun.
	writeExe(t, filepath.Join(b.bin, "bolt"), "#!/bin/sh\necho other\n")
	out, code := b.install(t, data(srv.URL))
	if code != 0 || !strings.Contains(out, "SUCCESS") {
		t.Fatalf("rerun exit %d:\n%s", code, out)
	}
	splitBlock(t, readFile(t, filepath.Join(b.home, ".bashrc")))
}

func TestBashLeavesPlainClaudeAlone(t *testing.T) {
	b := newBashEnv(t)
	srv := modelsServer(t, testKey)
	os.WriteFile(filepath.Join(b.home, ".bashrc"), []byte(userRC), 0o644)
	if out, code := b.install(t, data(srv.URL)); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	before, _, after := splitBlock(t, readFile(t, filepath.Join(b.home, ".bashrc")))
	if strings.Contains(before+after, "ANTHROPIC_") || strings.Contains(before+after, "CLAUDE_CONFIG_DIR") {
		t.Errorf("env var outside the block:\n%s%s", before, after)
	}
	out, _ := b.run(t, `. "$HOME/.bashrc"; claude hi`)
	if !strings.Contains(out, "stub-claude URL= TOKEN= DIR= ARGS=hi") {
		t.Errorf("plain claude affected:\n%s", out)
	}
}

func TestBashLiveTestFailure(t *testing.T) {
	b := newBashEnv(t)
	srv := modelsServer(t, "dvk_other")
	out, code := b.install(t, data(srv.URL))
	if code == 0 || strings.Contains(out, "SUCCESS") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if !strings.Contains(out, "401") {
		t.Errorf("status code not shown:\n%s", out)
	}
}

func TestBashWarnsWithoutClaude(t *testing.T) {
	b := newBashEnv(t)
	os.Remove(filepath.Join(b.bin, "claude"))
	srv := modelsServer(t, testKey)
	out, code := b.install(t, data(srv.URL))
	if code != 0 || !strings.Contains(out, "Claude Code") || !strings.Contains(out, "SUCCESS") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

func TestBashDeviceNameInert(t *testing.T) {
	b := newBashEnv(t)
	srv := modelsServer(t, testKey)
	d := data(srv.URL)
	d.DeviceName = `Bob's "laptop" $(touch pwned1) ` + "`touch pwned2`" + ` ’x‘ ${HOME}`
	out, code := b.install(t, d)
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if !strings.Contains(out, d.DeviceName) {
		t.Errorf("name not printed literally:\n%s", out)
	}
	for _, f := range []string{"pwned1", "pwned2"} {
		if exists(filepath.Join(b.work, f)) || exists(filepath.Join(b.home, f)) {
			t.Errorf("%s created: name was executed", f)
		}
	}
}

// ---------- PowerShell ----------

func findPwsh(t *testing.T) string {
	t.Helper()
	// setup.ps1 only ever runs on Windows: it uses the registry and the
	// case-insensitive $env:Path, which pwsh on Linux and macOS lack.
	if runtime.GOOS != "windows" {
		t.Skip("setup.ps1 targets Windows only")
	}
	p, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not found")
	}
	return p
}

type pwshEnv struct {
	pwsh                       string
	appdata, local, user, prof string
	bin                        string
	policy                     string // DEVICE_INVITES_TEST_POLICY; "" leaves it unset
	scopes                     string // DEVICE_INVITES_TEST_POLICY_SCOPES; "" leaves it unset
}

func newPwshEnv(t *testing.T) *pwshEnv {
	t.Helper()
	e := &pwshEnv{pwsh: findPwsh(t), appdata: t.TempDir(), local: t.TempDir(), user: t.TempDir(), bin: t.TempDir(), policy: "RemoteSigned"}
	e.prof = filepath.Join(t.TempDir(), "profile.ps1")
	if runtime.GOOS == "windows" {
		os.WriteFile(filepath.Join(e.bin, "claude.cmd"), []byte("@echo off\r\necho stub-claude URL=%ANTHROPIC_BASE_URL% TOKEN=%ANTHROPIC_AUTH_TOKEN% DIR=%CLAUDE_CONFIG_DIR% ARGS=%*\r\n"), 0o755)
	} else {
		writeExe(t, filepath.Join(e.bin, "claude"), "#!/bin/sh\necho stub-claude\n")
	}
	return e
}

func (e *pwshEnv) env() []string {
	sys := "/usr/bin:/bin"
	if runtime.GOOS == "windows" {
		sys = os.Getenv("SystemRoot") + `\System32`
	}
	var env []string
	for _, kv := range cleanEnv() {
		if !strings.HasPrefix(strings.ToUpper(kv), "DEVICE_INVITES_TEST_POLICY") {
			env = append(env, kv)
		}
	}
	if e.policy != "" {
		env = append(env, "DEVICE_INVITES_TEST_POLICY="+e.policy)
	}
	if e.scopes != "" {
		env = append(env, "DEVICE_INVITES_TEST_POLICY_SCOPES="+e.scopes)
	}
	return append(env,
		"APPDATA="+e.appdata, "LOCALAPPDATA="+e.local, "USERPROFILE="+e.user,
		"PATH="+e.bin+string(os.PathListSeparator)+sys,
		"DEVICE_INVITES_TEST_PROFILE="+e.prof,
		"DEVICE_INVITES_TEST_SKIP_USER_PATH=1",
		"NO_PROXY=*", "HTTP_PROXY=", "HTTPS_PROXY=",
		// Make pwsh pick its own modules even when started from Windows PowerShell.
		"PSModulePath=")
}

// pwshRun runs a command in a fresh pwsh with no profile.
func (e *pwshEnv) run(t *testing.T, command string) string {
	t.Helper()
	// -ExecutionPolicy Bypass sets a Process-scope policy, like many real
	// sessions have; the script must ignore it when deciding about the profile.
	cmd := exec.Command(e.pwsh, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", command)
	cmd.Env = e.env()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pwsh: %v\n%s", err, out)
	}
	return string(out)
}

// install mimics `irm ... | iex` and prints AFTER, which proves the script
// returned control to the caller's session instead of calling exit.
func (e *pwshEnv) install(t *testing.T, d ScriptData) string {
	t.Helper()
	script, err := renderSetupScript("ps1", d)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "setup.ps1")
	os.WriteFile(p, script, 0o644)
	out := e.run(t, `Get-Content -Raw -LiteralPath '`+p+`' | Invoke-Expression; Write-Host 'AFTER-SCRIPT'`)
	if !strings.Contains(out, "AFTER-SCRIPT") {
		t.Fatalf("script did not return control:\n%s", out)
	}
	return out
}

func (e *pwshEnv) shim() string {
	return filepath.Join(e.local, "device-invites", "bin", "bolt.cmd")
}

func TestPwshScript(t *testing.T) {
	e := newPwshEnv(t)
	srv := modelsServer(t, testKey)
	os.WriteFile(e.prof, []byte("# my profile\r\nSet-Alias ll Get-ChildItem\r\n"), 0o644)
	out := e.install(t, data(srv.URL))
	if !strings.Contains(out, "SUCCESS. Open a new terminal and type: bolt") {
		t.Errorf("no SUCCESS:\n%s", out)
	}
	if got := readFile(t, filepath.Join(e.appdata, "bolt", "key")); got != testKey {
		t.Errorf("key file = %q", got)
	}
	if got := readFile(t, filepath.Join(e.user, ".claude-bolt", "bolt-settings.json")); strings.TrimSpace(got) != "{}" {
		t.Errorf("settings = %q", got)
	}
	shim := readFile(t, e.shim())
	for _, want := range []string{"@echo off\r\n", "setlocal\r\n", `set /p ANTHROPIC_AUTH_TOKEN=<"%APPDATA%\bolt\key"` + "\r\n", `claude --settings "%USERPROFILE%\.claude-bolt\bolt-settings.json" %*` + "\r\n"} {
		if !strings.Contains(shim, want) {
			t.Errorf("shim missing %q:\n%s", want, shim)
		}
	}
	if strings.Contains(shim, testKey) {
		t.Error("key written into the shim")
	}
	prof := readFile(t, e.prof)
	before, _, _ := splitBlock(t, prof)
	if before != "# my profile\r\nSet-Alias ll Get-ChildItem\r\n" {
		t.Errorf("profile user text changed: %q", before)
	}
	if strings.Contains(prof, testKey) {
		t.Error("key written into the profile")
	}

	// Rerun: still one block, user text intact.
	e.install(t, data(srv.URL))
	before, _, _ = splitBlock(t, readFile(t, e.prof))
	if before != "# my profile\r\nSet-Alias ll Get-ChildItem\r\n" {
		t.Errorf("profile user text changed on rerun: %q", before)
	}
}

func TestPwshRestrictedPolicy(t *testing.T) {
	e := newPwshEnv(t)
	e.policy = "Restricted"
	srv := modelsServer(t, testKey)
	out := e.install(t, data(srv.URL))
	if !strings.Contains(out, "SUCCESS") {
		t.Errorf("no SUCCESS:\n%s", out)
	}
	if exists(e.prof) {
		t.Error("profile touched under Restricted policy")
	}
	if !exists(e.shim()) {
		t.Error("shim missing under Restricted policy")
	}
}

func TestPwshRefusesExistingCommand(t *testing.T) {
	e := newPwshEnv(t)
	if runtime.GOOS == "windows" {
		os.WriteFile(filepath.Join(e.bin, "bolt.cmd"), []byte("@echo off\r\necho other\r\n"), 0o755)
	} else {
		writeExe(t, filepath.Join(e.bin, "bolt"), "#!/bin/sh\necho other\n")
	}
	srv := modelsServer(t, testKey)
	out := e.install(t, data(srv.URL))
	if !strings.Contains(out, refuseMsg) {
		t.Errorf("missing refusal:\n%s", out)
	}
	for _, p := range []string{filepath.Join(e.appdata, "bolt"), e.shim(), e.prof, filepath.Join(e.user, ".claude-bolt")} {
		if exists(p) {
			t.Errorf("%s written on refusal", p)
		}
	}
}

func TestPwshLiveTestFailure(t *testing.T) {
	e := newPwshEnv(t)
	srv := modelsServer(t, "dvk_other")
	out := e.install(t, data(srv.URL))
	if strings.Contains(out, "SUCCESS") || !strings.Contains(out, "401") {
		t.Errorf("output:\n%s", out)
	}
}

func TestPwshDeviceNameInert(t *testing.T) {
	e := newPwshEnv(t)
	d := data("https://x.example.com")
	d.DeviceName = nastyName
	script, err := renderSetupScript("ps1", d)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "setup.ps1")
	os.WriteFile(p, script, 0o644)
	// Parse without running and read back the value assigned to $DeviceName.
	out := e.run(t, `$errs = $null; $ast = [System.Management.Automation.Language.Parser]::ParseFile('`+p+`', [ref]$null, [ref]$errs);
if ($errs.Count) { 'PARSE-ERRORS'; $errs | ForEach-Object { $_.Message } }
$a = $ast.FindAll({ param($n) $n -is [System.Management.Automation.Language.AssignmentStatementAst] -and $n.Left.Extent.Text -eq '$DeviceName' }, $true) | Select-Object -First 1
'VALUE=' + [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($a.Right.Expression.Value))`)
	if strings.Contains(out, "PARSE-ERRORS") {
		t.Fatalf("parse errors:\n%s", out)
	}
	want := "VALUE=" + base64.StdEncoding.EncodeToString([]byte(nastyName))
	if !strings.Contains(out, want) {
		t.Errorf("device name not preserved literally:\n%s", out)
	}

	// Running it with a safe-to-print variant prints the name literally.
	srv := modelsServer(t, testKey)
	d = data(srv.URL)
	d.DeviceName = `Bob's "laptop" $(Set-Content pwned1 x) ` + "`$HOME" + ` %PATH%`
	got := e.install(t, d)
	if !strings.Contains(got, d.DeviceName) {
		t.Errorf("name not printed literally:\n%s", got)
	}
}

func TestPwshShimAndProfileRunClaude(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd shim needs Windows")
	}
	e := newPwshEnv(t)
	srv := modelsServer(t, testKey)
	e.install(t, data(srv.URL))
	want := "stub-claude URL=" + srv.URL + " TOKEN=" + testKey + " DIR=" + e.user + `\.claude-bolt ARGS=--settings "` + e.user + `\.claude-bolt\bolt-settings.json" --foo`

	cmd := exec.Command(os.Getenv("SystemRoot")+`\System32\cmd.exe`, "/c", e.shim(), "--foo")
	cmd.Env = e.env()
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), want) {
		t.Errorf("shim: %v\nwant %q in:\n%s", err, want, out)
	}

	got := e.run(t, `. '`+e.prof+`'; bolt --foo; Write-Host ('after=[' + [string]$env:ANTHROPIC_BASE_URL + '][' + [string]$env:ANTHROPIC_AUTH_TOKEN + ']')`)
	if !strings.Contains(got, "stub-claude URL="+srv.URL+" TOKEN="+testKey) {
		t.Errorf("profile function:\n%s", got)
	}
	if !strings.Contains(got, "after=[][]") {
		t.Errorf("profile function leaked env:\n%s", got)
	}
}

const profileUser = "# my profile\r\nSet-Alias ll Get-ChildItem\r\n"

func utf16le(s string) []byte {
	b := []byte{0xFF, 0xFE}
	for _, r := range utf16.Encode([]rune(s)) {
		b = append(b, byte(r), byte(r>>8))
	}
	return b
}

func fromUTF16LE(t *testing.T, b []byte) string {
	t.Helper()
	if len(b) < 2 || b[0] != 0xFF || b[1] != 0xFE || len(b)%2 != 0 {
		t.Fatalf("not UTF-16 LE with BOM: % x", b[:min(len(b), 8)])
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 2; i < len(b); i += 2 {
		u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
	}
	return string(utf16.Decode(u))
}

func TestPwshUTF16Profile(t *testing.T) {
	e := newPwshEnv(t)
	srv := modelsServer(t, testKey)
	os.WriteFile(e.prof, utf16le(profileUser), 0o644)
	e.install(t, data(srv.URL))
	raw, _ := os.ReadFile(e.prof)
	before, _, _ := splitBlock(t, fromUTF16LE(t, raw))
	if before != profileUser {
		t.Errorf("profile user text changed: %q", before)
	}
	e.install(t, data(srv.URL))
	raw, _ = os.ReadFile(e.prof)
	before, _, _ = splitBlock(t, fromUTF16LE(t, raw))
	if before != profileUser {
		t.Errorf("profile user text changed on rerun: %q", before)
	}
}

func TestPwshAnsiProfileLeftAlone(t *testing.T) {
	e := newPwshEnv(t)
	srv := modelsServer(t, testKey)
	ansi := []byte("# caf\xe9\r\nSet-Alias ll Get-ChildItem\r\n") // Windows-1252, not valid UTF-8
	os.WriteFile(e.prof, ansi, 0o644)
	out := e.install(t, data(srv.URL))
	if got, _ := os.ReadFile(e.prof); string(got) != string(ansi) {
		t.Errorf("ANSI profile changed: % x", got)
	}
	if !strings.Contains(out, "left alone") || !strings.Contains(out, "SUCCESS") || !exists(e.shim()) {
		t.Errorf("output:\n%s", out)
	}
}

func TestPwshRefusesReversedProfileMarkers(t *testing.T) {
	e := newPwshEnv(t)
	srv := modelsServer(t, testKey)
	prof := "x\r\n" + endMark + "\r\n" + beginMark + "\r\n"
	os.WriteFile(e.prof, []byte(prof), 0o644)
	out := e.install(t, data(srv.URL))
	if !strings.Contains(out, "marker lines") || strings.Contains(out, "SUCCESS") {
		t.Errorf("output:\n%s", out)
	}
	if readFile(t, e.prof) != prof || exists(e.shim()) || exists(filepath.Join(e.appdata, "bolt")) {
		t.Error("files written despite broken markers")
	}
}

// Without DEVICE_INVITES_TEST_POLICY the script judges the policy a new
// window gets from the persistent scopes, ignoring this session's Process
// scope (pwsh runs with -ExecutionPolicy Bypass in these tests).
func TestPwshNewSessionPolicy(t *testing.T) {
	cases := []struct {
		scopes  string
		profile bool
	}{
		{"MachinePolicy=Undefined", false}, // all Undefined: Restricted
		{"CurrentUser=RemoteSigned", true},
		{"LocalMachine=RemoteSigned", true},
		{"CurrentUser=Unrestricted,LocalMachine=Restricted", true},
		{"MachinePolicy=AllSigned,CurrentUser=Unrestricted", false},
		{"UserPolicy=Restricted,LocalMachine=Bypass", false},
	}
	for _, c := range cases {
		e := newPwshEnv(t)
		e.policy = ""
		e.scopes = c.scopes
		srv := modelsServer(t, testKey)
		out := e.install(t, data(srv.URL))
		if exists(e.prof) != c.profile || !strings.Contains(out, "SUCCESS") {
			t.Errorf("scopes %q: profile written=%v, want %v\n%s", c.scopes, exists(e.prof), c.profile, out)
		}
	}
}

// With no hooks at all the real Get-ExecutionPolicy -Scope calls run (read-only).
func TestPwshRealPolicyLookup(t *testing.T) {
	e := newPwshEnv(t)
	e.policy = ""
	srv := modelsServer(t, testKey)
	out := e.install(t, data(srv.URL))
	if !strings.Contains(out, "SUCCESS") || strings.Contains(out, "Setup failed") {
		t.Errorf("output:\n%s", out)
	}
}

// ---------- status line ----------

const wantStatuslineJSON = `{"statusLine":{"type":"command","command":"npx -y cpa-statusline@1.3.0 --device","padding":0}}`
const nodeMessage = "Node.js 22 or newer wasn't found, so the status line is off. Install Node.js, then set this device up again with a new invite (Re-invite on the Devices tab) to turn it on."

func sameJSON(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("settings are not valid JSON: %v\n%q", err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("settings = %s, want %s", got, want)
	}
}

func (b *bashEnv) stubNode(t *testing.T, version string) {
	t.Helper()
	writeExe(t, filepath.Join(b.bin, "node"), "#!/bin/sh\necho "+version+"\n")
}

func (b *bashEnv) settings(t *testing.T) string {
	return readFile(t, filepath.Join(b.home, ".claude-bolt", "bolt-settings.json"))
}

func TestBashStatuslineWithNode22(t *testing.T) {
	b := newBashEnv(t)
	b.stubNode(t, "v22.11.0")
	out, code := b.install(t, data(modelsServer(t, testKey).URL))
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	sameJSON(t, b.settings(t), wantStatuslineJSON)
	if strings.Contains(out, nodeMessage) || !strings.Contains(out, "Status line: on") {
		t.Errorf("output:\n%s", out)
	}
}

func TestBashStatuslineOldNode(t *testing.T) {
	b := newBashEnv(t)
	b.stubNode(t, "v20.1.0")
	out, code := b.install(t, data(modelsServer(t, testKey).URL))
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	sameJSON(t, b.settings(t), "{}")
	if !strings.Contains(out, nodeMessage) {
		t.Errorf("no Node message:\n%s", out)
	}
}

func TestBashStatuslineNoNode(t *testing.T) {
	b := newBashEnv(t)
	out, code := b.install(t, data(modelsServer(t, testKey).URL))
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	sameJSON(t, b.settings(t), "{}")
	if !strings.Contains(out, nodeMessage) {
		t.Errorf("no Node message:\n%s", out)
	}
}

func TestBashStatuslineBrokenNode(t *testing.T) {
	b := newBashEnv(t)
	writeExe(t, filepath.Join(b.bin, "node"), "#!/bin/sh\necho v22.0.0\nexit 1\n")
	out, code := b.install(t, data(modelsServer(t, testKey).URL))
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	sameJSON(t, b.settings(t), "{}")
}

func TestBashRerunUpdatesSettings(t *testing.T) {
	b := newBashEnv(t)
	srv := modelsServer(t, testKey)
	if _, code := b.install(t, data(srv.URL)); code != 0 {
		t.Fatal("first run failed")
	}
	sameJSON(t, b.settings(t), "{}")
	b.stubNode(t, "v22.11.0")
	if _, code := b.install(t, data(srv.URL)); code != 0 {
		t.Fatal("second run failed")
	}
	sameJSON(t, b.settings(t), wantStatuslineJSON)
}

func TestBashStatuslineEscapesCommand(t *testing.T) {
	b := newBashEnv(t)
	b.stubNode(t, "v22.0.0")
	d := data(modelsServer(t, testKey).URL)
	d.StatuslineCommand = `run "it" \ now's`
	if out, code := b.install(t, d); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	sameJSON(t, b.settings(t), `{"statusLine":{"type":"command","command":"run \"it\" \\ now's","padding":0}}`)
}

func (e *pwshEnv) stubNode(t *testing.T, version string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.bin, "node.cmd"), []byte("@echo off\r\necho "+version+"\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (e *pwshEnv) settings(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.user, ".claude-bolt", "bolt-settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
		t.Error("settings file has a BOM")
	}
	return b
}

func TestPwshStatuslineWithNode22(t *testing.T) {
	e := newPwshEnv(t)
	e.stubNode(t, "v22.11.0")
	out := e.install(t, data(modelsServer(t, testKey).URL))
	sameJSON(t, string(e.settings(t)), wantStatuslineJSON)
	if strings.Contains(out, nodeMessage) || !strings.Contains(out, "Status line: on") {
		t.Errorf("output:\n%s", out)
	}
}

func TestPwshStatuslineNoNode(t *testing.T) {
	e := newPwshEnv(t)
	out := e.install(t, data(modelsServer(t, testKey).URL))
	sameJSON(t, string(e.settings(t)), "{}")
	if !strings.Contains(out, nodeMessage) {
		t.Errorf("no Node message:\n%s", out)
	}
}

func TestPwshStatuslineOldNodeAndRerun(t *testing.T) {
	e := newPwshEnv(t)
	srv := modelsServer(t, testKey)
	e.stubNode(t, "v20.1.0")
	out := e.install(t, data(srv.URL))
	sameJSON(t, string(e.settings(t)), "{}")
	if !strings.Contains(out, nodeMessage) {
		t.Errorf("no Node message:\n%s", out)
	}
	e.stubNode(t, "v22.11.0")
	if out := e.install(t, data(srv.URL)); !strings.Contains(out, "SUCCESS") || strings.Contains(out, nodeMessage) {
		t.Fatalf("rerun output:\n%s", out)
	}
	sameJSON(t, string(e.settings(t)), wantStatuslineJSON)
}

func TestPwshStatuslineEscapesCommand(t *testing.T) {
	e := newPwshEnv(t)
	e.stubNode(t, "v22.0.0")
	d := data(modelsServer(t, testKey).URL)
	d.StatuslineCommand = `run "it" \ now's`
	if out := e.install(t, d); !strings.Contains(out, "SUCCESS") {
		t.Fatalf("install output:\n%s", out)
	}
	sameJSON(t, string(e.settings(t)), `{"statusLine":{"type":"command","command":"run \"it\" \\ now's","padding":0}}`)
}
