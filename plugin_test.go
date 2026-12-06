package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestRegistrationDeclaresCapabilities(t *testing.T) {
	t.Cleanup(stopFlushLoop)
	raw, err := handleMethod("plugin.register", []byte(`{"config_yaml":""}`))
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			Capabilities map[string]bool `json:"capabilities"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if !env.OK {
		t.Fatalf("not ok: %s", raw)
	}
	for _, k := range []string{"frontend_auth_provider", "frontend_auth_provider_omit_body", "management_api", "usage_plugin", "response_interceptor", "response_stream_interceptor"} {
		if !env.Result.Capabilities[k] {
			t.Errorf("capability %s not true", k)
		}
	}
	if env.Result.Capabilities["frontend_auth_provider_exclusive"] {
		t.Error("frontend_auth_provider_exclusive must not be set")
	}
}

func TestIdentifierIsPluginName(t *testing.T) {
	raw, err := handleMethod("frontend_auth.identifier", nil)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			Identifier string `json:"identifier"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if !env.OK || env.Result.Identifier != "device-invites" {
		t.Fatalf("got %s", raw)
	}
}

func TestUnimplementedMethodsReturnUnknownMethod(t *testing.T) {
	raw, err := handleMethod("no.such.method", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"unknown_method"`) {
		t.Fatalf("got %s", raw)
	}
}

func TestConfigPublicURLTrimmed(t *testing.T) {
	t.Cleanup(stopFlushLoop)
	req, _ := json.Marshal(map[string]any{"config_yaml": []byte(`public_url: "https://x.example.com/"` + "\n")})
	if _, err := handleMethod("plugin.register", req); err != nil {
		t.Fatal(err)
	}
	if got := loadedConfig().publicBase(); got != "https://x.example.com" {
		t.Fatalf("publicBase = %q", got)
	}
	if _, err := handleMethod("plugin.reconfigure", []byte(`{"config_yaml":""}`)); err != nil {
		t.Fatal(err)
	}
	if got := loadedConfig().publicBase(); got != "" {
		t.Fatalf("publicBase after reconfigure = %q", got)
	}
}

func TestDataPath(t *testing.T) {
	if got := (pluginConfig{DataDir: "/srv/data"}).dataPath(); got != "/srv/data" {
		t.Fatalf("dataPath = %q", got)
	}
	if got := (pluginConfig{}).dataPath(); !strings.HasSuffix(strings.ReplaceAll(got, "\\", "/"), "device-invites") {
		t.Fatalf("default dataPath = %q", got)
	}
}

// The host HTML-escapes plugin metadata and the panel renders it as text.
func TestConfigFieldDescriptionsArePlain(t *testing.T) {
	meta := registration()["metadata"].(pluginapi.Metadata)
	if len(meta.ConfigFields) == 0 {
		t.Fatal("no config fields")
	}
	for _, f := range meta.ConfigFields {
		if strings.ContainsAny(f.Description, `'"&<>`) {
			t.Errorf("%s description contains a character the host will escape: %q", f.Name, f.Description)
		}
	}
}
