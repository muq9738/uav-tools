package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/muq9738/uav-tools/app/internal/terralink"
)

func TestTerraRequiresLocalWindow(t *testing.T) {
	cases := []struct {
		host, peer, origin string
		allowed            bool
	}{
		{"127.0.0.1:8990", "127.0.0.1:4500", "http://127.0.0.1:8990", true},
		{"[::1]:8990", "[::1]:4500", "https://[::1]:8990", true},
		{"localhost:8990", "127.0.0.1:4500", "http://localhost:8991", false},
		{"localhost:8990", "192.0.2.2:4500", "http://localhost:8990", false},
		{"localhost:8990", "127.0.0.1:4500", "", false},
		{"example.com", "127.0.0.1:4500", "http://example.com", false},
	}
	for _, tc := range cases {
		r := httptest.NewRequest("POST", "http://"+tc.host+"/api/terra/reconstruction", nil)
		r.RemoteAddr = tc.peer
		r.Header.Set("Origin", tc.origin)
		if got := localTerraRequest(r); got != tc.allowed {
			t.Errorf("origin %q, peer %q: got %t", tc.origin, tc.peer, got)
		}
	}
}

func TestTerraLinkRoutes(t *testing.T) {
	server, _ := newTestServer(t, Options{DataDir: t.TempDir()})
	base := server.URL + "/api/terra-link"
	do := func(method, path, body string, headers map[string]string) (int, map[string]any) {
		req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	status, overview := do("GET", "", "", nil)
	if runs, ok := overview["runs"].([]any); status != http.StatusOK || !ok || len(runs) != 0 {
		t.Fatalf("empty overview: status %d, runs %#v; want 200 and []", status, overview["runs"])
	}
	if status, _ := do("PUT", "/settings", `{"enabled":true}`, nil); status != http.StatusForbidden {
		t.Fatalf("settings without local settings header: %d", status)
	}
	if status, _ := do("GET", "", "", map[string]string{"Origin": "http://evil.example"}); status != http.StatusForbidden {
		t.Fatalf("foreign origin accepted: %d", status)
	}
	if status, _ := do("POST", "/terra", `{"name":"a","photos":"/tmp"}`, nil); status != http.StatusGone {
		t.Fatalf("terra submit while disabled: %d", status)
	}
	status, s := do("PUT", "/settings", `{"enabled":true,"webhookUrl":""}`, map[string]string{"X-Jinggou-Settings": "1"})
	if status != 200 || s["enabled"] != false {
		t.Fatalf("enable: %d %v", status, s)
	}
	if status, _ := do("GET", "/terra?name=a", "", nil); status != http.StatusGone {
		t.Fatalf("legacy lookup: %d", status)
	}
	status, run := do("POST", "/events", `{"run":"c1","taskId":"2798","env":"aicadprod","name":"17_2798","node":"claim","state":"succeeded"}`, nil)
	if status != 200 || run["state"] != "running" {
		t.Fatalf("event: %d %v", status, run)
	}
	if status, _ := do("POST", "/events", `{"run":"c1","taskId":"2798","node":"reconstruct","state":"succeeded"}`, nil); status != http.StatusBadRequest {
		t.Fatalf("external update of observed Terra stage: %d", status)
	}
	status, alert := do("POST", "/alerts", `{"run":"c1","env":"e","taskId":"2798","message":"图片下载失败"}`, nil)
	if status != 200 || alert["webhook"] != "off" {
		t.Fatalf("alert: %d %v", status, alert)
	}
	status, all := do("GET", "", "", nil)
	runs, _ := all["runs"].([]any)
	if status != 200 || len(runs) != 1 || len(all["nodes"].([]any)) != len(terralink.Nodes) || all["settings"].(map[string]any)["enabled"] != false {
		t.Fatalf("overview: %d %v", status, all)
	}
}
