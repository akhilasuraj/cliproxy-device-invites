package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type privacyResp struct {
	Headers      http.Header
	Body         []byte
	ClearHeaders []string
	DropChunk    bool
}

func callPrivacy(t *testing.T, method string, req any) privacyResp {
	t.Helper()
	raw, _ := json.Marshal(req)
	out, err := handleMethod(method, raw)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(out, &env); err != nil || !env.OK {
		t.Fatalf("bad envelope %s", out)
	}
	var resp privacyResp
	json.Unmarshal(env.Result, &resp)
	return resp
}

func TestOrgHeaderClearedForDevice(t *testing.T) {
	h := http.Header{"X-Api-Key": {"dvk_abc"}}
	r := callPrivacy(t, "response.intercept_after", pluginapi.ResponseInterceptRequest{RequestHeaders: h})
	if len(r.ClearHeaders) != 1 || r.ClearHeaders[0] != "anthropic-organization-id" || len(r.Body) != 0 {
		t.Fatalf("%+v", r)
	}
	s := callPrivacy(t, "response.intercept_stream_chunk", pluginapi.StreamChunkInterceptRequest{RequestHeaders: h, ChunkIndex: pluginapi.StreamChunkHeaderInitIndex})
	if len(s.ClearHeaders) != 1 || s.ClearHeaders[0] != "anthropic-organization-id" || len(s.Body) != 0 || s.DropChunk {
		t.Fatalf("%+v", s)
	}
}

func TestOrgHeaderKeptForOwner(t *testing.T) {
	h := http.Header{"Authorization": {"Bearer sk-owner"}}
	r := callPrivacy(t, "response.intercept_after", pluginapi.ResponseInterceptRequest{RequestHeaders: h})
	if len(r.ClearHeaders) != 0 || len(r.Body) != 0 {
		t.Fatalf("%+v", r)
	}
	s := callPrivacy(t, "response.intercept_stream_chunk", pluginapi.StreamChunkInterceptRequest{RequestHeaders: h, ChunkIndex: pluginapi.StreamChunkHeaderInitIndex})
	if len(s.ClearHeaders) != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestStreamPayloadChunkIgnored(t *testing.T) {
	h := http.Header{"X-Api-Key": {"dvk_abc"}}
	s := callPrivacy(t, "response.intercept_stream_chunk", pluginapi.StreamChunkInterceptRequest{RequestHeaders: h, ChunkIndex: 0})
	if len(s.ClearHeaders) != 0 || len(s.Body) != 0 || s.DropChunk {
		t.Fatalf("%+v", s)
	}
}

func TestPrivacyMalformedJSON(t *testing.T) {
	for _, m := range []string{"response.intercept_after", "response.intercept_stream_chunk"} {
		out, err := handleMethod(m, []byte("{nope"))
		if err != nil {
			t.Fatal(err)
		}
		var env struct {
			OK bool `json:"ok"`
		}
		json.Unmarshal(out, &env)
		if env.OK {
			t.Fatalf("%s: expected error envelope", m)
		}
	}
}
