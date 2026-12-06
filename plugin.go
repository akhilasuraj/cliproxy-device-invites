package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"gopkg.in/yaml.v3"
)

const (
	pluginName    = "device-invites"
	pluginTitle   = "Device Invites"
	pluginVersion = "0.2.0"
	// statuslineVersion is the cpa-statusline release the setup scripts pin.
	statuslineVersion = "1.3.0"
)

// pluginConfig mirrors plugins.configs.device-invites in config.yaml.
type pluginConfig struct {
	PublicURL string
	DataDir   string
}

// dataPath is the folder that holds devices.json. Empty DataDir means the user config folder.
func (c pluginConfig) dataPath() string {
	if d := strings.TrimSpace(c.DataDir); d != "" {
		return d
	}
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, pluginName)
}

// publicBase is the public address without a trailing slash.
func (c pluginConfig) publicBase() string {
	return strings.TrimRight(strings.TrimSpace(c.PublicURL), "/")
}

func parseConfig(data []byte) (pluginConfig, error) {
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return pluginConfig{}, err
	}
	cfg := pluginConfig{}
	if v, ok := raw["public_url"]; ok && v != nil {
		cfg.PublicURL = strings.TrimSpace(fmt.Sprint(v))
	}
	if v, ok := raw["data_dir"]; ok && v != nil {
		cfg.DataDir = strings.TrimSpace(fmt.Sprint(v))
	}
	return cfg, nil
}

var currentConfig atomic.Value // pluginConfig

func loadedConfig() pluginConfig {
	if cfg, ok := currentConfig.Load().(pluginConfig); ok {
		return cfg
	}
	return pluginConfig{}
}

func configure(raw []byte) error {
	var req struct {
		ConfigYAML []byte `json:"config_yaml"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return err
		}
	}
	cfg := pluginConfig{}
	if len(req.ConfigYAML) > 0 {
		parsed, err := parseConfig(req.ConfigYAML)
		if err != nil {
			return fmt.Errorf("decode plugin config: %w", err)
		}
		cfg = parsed
	}
	currentConfig.Store(cfg)
	currentStore() // (re)open when the data path changed
	return nil
}

var (
	storeMu   sync.Mutex
	storeInst *Store
)

// currentStore returns the plugin-wide store, opened at the configured data
// path. A changed data path flushes the old store and opens a new one.
func currentStore() *Store {
	path := filepath.Join(loadedConfig().dataPath(), "devices.json")
	storeMu.Lock()
	defer storeMu.Unlock()
	if storeInst == nil || storeInst.Path() != path {
		if storeInst != nil {
			_ = storeInst.Flush()
		}
		storeInst = OpenStore(path)
	}
	return storeInst
}

// shutdownPlugin runs when the host unloads the plugin: stop batching and save.
func shutdownPlugin() {
	stopFallback()
	stopFlushLoop()
	_ = currentStore().Flush()
}

func handleMethod(method string, request []byte) ([]byte, error) {
	switch method {
	case pluginabi.MethodPluginRegister, pluginabi.MethodPluginReconfigure:
		if err := configure(request); err != nil {
			return nil, err
		}
		startFlushLoop(defaultFlushEvery)
		startFallback()
		return okEnvelope(registration())
	case pluginabi.MethodFrontendAuthIdentifier:
		return okEnvelope(map[string]string{"identifier": pluginName})
	case pluginabi.MethodFrontendAuthAuthenticate:
		return authenticate(request)
	case pluginabi.MethodUsageHandle:
		return handleUsage(request)
	case pluginabi.MethodResponseInterceptAfter:
		return handleResponseIntercept(request)
	case pluginabi.MethodResponseInterceptStreamChunk:
		return handleStreamIntercept(request)
	case pluginabi.MethodManagementRegister:
		return okEnvelope(managementRegistration())
	case pluginabi.MethodManagementHandle:
		return handleManagement(request)
	default:
		return errorEnvelope("unknown_method", "unknown method: "+method), nil
	}
}

func registration() map[string]any {
	return map[string]any{
		"schema_version": pluginabi.SchemaVersion,
		"metadata": pluginapi.Metadata{
			Name:             pluginName,
			Version:          pluginVersion,
			Author:           "Akhila Abesinghe",
			GitHubRepository: "https://github.com/akhilasuraj/cliproxy-device-invites",
			// The host HTML-escapes descriptions and the panel shows them as plain text, so keep
			// them free of ' " & < > (TestConfigFieldDescriptionsArePlain guards this).
			ConfigFields: []pluginapi.ConfigField{
				{
					Name:        "public_url",
					Type:        pluginapi.ConfigFieldTypeString,
					Default:     "",
					Description: "The address devices use to reach this proxy, for example https://claude.example.com. Invite links are built from it.",
				},
				{
					Name:        "data_dir",
					Type:        pluginapi.ConfigFieldTypeString,
					Default:     "",
					Description: "Where the device list is kept. Leave empty to use your user config folder. In Docker, point it at a mounted volume.",
				},
			},
		},
		"capabilities": map[string]any{
			"frontend_auth_provider":           true,
			"frontend_auth_provider_omit_body": true,
			"management_api":                   true,
			"usage_plugin":                     true,
			"response_interceptor":             true,
			"response_stream_interceptor":      true,
		},
	}
}
