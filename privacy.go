package main

import (
	"encoding/json"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const orgHeader = "anthropic-organization-id"

// handleResponseIntercept hides the account's organization ID from devices.
// It never touches the body.
func handleResponseIntercept(raw []byte) ([]byte, error) {
	var req pluginapi.ResponseInterceptRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return errorEnvelope("bad_request", "invalid response intercept request: "+err.Error()), nil
	}
	if len(extractDeviceKeys(req.RequestHeaders)) == 0 {
		return okEnvelope(pluginapi.ResponseInterceptResponse{})
	}
	return okEnvelope(pluginapi.ResponseInterceptResponse{ClearHeaders: []string{orgHeader}})
}

// handleStreamIntercept does the same for streams. Headers only matter on the
// header-init call, so every payload chunk returns at once.
func handleStreamIntercept(raw []byte) ([]byte, error) {
	var req pluginapi.StreamChunkInterceptRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return errorEnvelope("bad_request", "invalid stream intercept request: "+err.Error()), nil
	}
	if req.ChunkIndex != pluginapi.StreamChunkHeaderInitIndex || len(extractDeviceKeys(req.RequestHeaders)) == 0 {
		return okEnvelope(pluginapi.StreamChunkInterceptResponse{})
	}
	return okEnvelope(pluginapi.StreamChunkInterceptResponse{ClearHeaders: []string{orgHeader}})
}
