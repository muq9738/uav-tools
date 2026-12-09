package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/muq9738/uav-tools/app/internal/jobs"
	"github.com/muq9738/uav-tools/app/internal/terra"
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
	if status, _ := do("POST", "/terra", `{"name":"a","photos":"/tmp"}`, nil); status != http.StatusConflict {
		t.Fatalf("terra submit while disabled: %d", status)
	}
	status, s := do("PUT", "/settings", `{"enabled":true,"webhookUrl":""}`, map[string]string{"X-Jinggou-Settings": "1"})
	if status != 200 || s["enabled"] != true {
		t.Fatalf("enable: %d %v", status, s)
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
	if status != 200 || len(runs) != 1 || len(all["nodes"].([]any)) != len(terralink.Nodes) || all["settings"].(map[string]any)["enabled"] != true {
		t.Fatalf("overview: %d %v", status, all)
	}
}

func TestWatchReconstruction(t *testing.T) {
	var got map[string]any
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"code":0}`))
	}))
	defer hook.Close()
	server, err := New(Options{Manager: mustManager(t), DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	server.watchInterval = time.Millisecond
	_ = server.link.SetSettings(terralink.Settings{Enabled: true, WebhookURL: hook.URL})
	steps := map[string][]string{"ok": {"running", "running", "ok"}, "bad": {"running", "fail"}}
	calls := map[string]int{}
	server.lookup = func(_ context.Context, name string) (*terra.Status, error) {
		seq := steps[name]
		st := seq[min(calls[name], len(seq)-1)]
		calls[name]++
		m := terra.Mission{Name: name}
		m.Reconstruction3D.Status, m.Reconstruction3D.Progress = st, float64(calls[name]*30)
		return &terra.Status{Exists: true, Missions: []terra.Mission{m}}, nil
	}
	for _, run := range []string{"ok", "bad"} {
		_, _ = server.link.Apply(terralink.Event{Run: run, TaskID: "2798", Env: "https://env", Node: "claim", State: "succeeded"})
		server.watchReconstruction(run, run)
	}
	runs := map[string]terralink.Run{}
	for _, r := range server.link.Runs() {
		runs[r.ID] = r
	}
	if n := runs["ok"].Nodes["reconstruct"]; n.State != "succeeded" || len(runs["ok"].Alerts) != 0 {
		t.Fatalf("ok: %+v %+v", n, runs["ok"].Alerts)
	}
	if n := runs["bad"].Nodes["reconstruct"]; n.State != "failed" || runs["bad"].State != "failed" || len(runs["bad"].Alerts) != 1 || runs["bad"].Alerts[0].Webhook != "sent" {
		t.Fatalf("bad: %+v %+v", n, runs["bad"].Alerts)
	}
	if got["message"] != "Terra 三维重建失败（任务名称：bad）" || got["taskId"] != "2798" || got["event"] != "terra-link.error" {
		t.Fatalf("event %+v", got)
	}
}

func TestStandaloneTerraClient(t *testing.T) {
	s, err := New(Options{Manager: mustManager(t), DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.link.SetSettings(terralink.Settings{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	s.submitTerra = func(_ context.Context, name, photos string) (*terra.Receipt, error) {
		r := &terra.Receipt{State: "exists", Mission: terra.Mission{Name: name, MissionID: 8123, MissionDir: photos}}
		r.Reconstruction3D.Status = "ok"
		return r, nil
	}
	h := httptest.NewServer(s.Handler())
	defer h.Close()
	status, receipt := postJSON(t, h.URL+"/api/terra-link/terra", map[string]string{"name": "Survey A", "photos": t.TempDir(), "client": "survey-app"})
	if status != 200 || receipt["run"] == nil || receipt["missionId"] != float64(8123) {
		t.Fatalf("receipt: %d %+v", status, receipt)
	}
	r, ok := s.link.Find(receipt["run"].(string))
	if !ok || r.State != "succeeded" || r.Client != "survey-app" || len(r.Nodes) != 4 {
		t.Fatalf("standalone run: %+v", r)
	}
}

func mustManager(t *testing.T) *jobs.Manager {
	t.Helper()
	manager, err := jobs.New(jobs.Config{Runner: &stubRunner{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	return manager
}
