package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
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
	station := &fakeTerra{}
	station.offline.Store(true)
	server, _ := newTestServer(t, Options{DataDir: t.TempDir(), Terra: station})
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
	headers := map[string]string{"X-Jinggou-Settings": "1"}
	if status, _ := do("PUT", "/settings", `{"enabled":true}`, headers); status != http.StatusServiceUnavailable {
		t.Fatalf("enabled without a connection: %d", status)
	}
	if status, state := do("GET", "/settings", "", nil); status != 200 || state["enabled"] != false || state["connected"] != false || state["active"] != false {
		t.Fatalf("offline settings: %d %v", status, state)
	}
	station.offline.Store(false)
	if status, state := do("GET", "/settings", "", nil); status != 200 || state["connected"] != true || state["active"] != false {
		t.Fatalf("connected with switch off: %d %v", status, state)
	}
	status, s := do("PUT", "/settings", `{"enabled":true,"webhookUrl":""}`, headers)
	if status != 200 || s["enabled"] != true || s["active"] != true {
		t.Fatalf("enable: %d %v", status, s)
	}
	station.offline.Store(true)
	if status, state := do("GET", "/settings", "", nil); status != 200 || state["enabled"] != true || state["active"] != false {
		t.Fatalf("disconnect lost the saved choice: %d %v", status, state)
	}
	if status, _ := do("POST", "/terra", `{"name":"test"}`, nil); status != http.StatusServiceUnavailable || len(station.submitted) != 0 {
		t.Fatalf("offline submission: %d, %v", status, station.submitted)
	}
	if status, state := do("PUT", "/settings", `{"webhookUrl":""}`, headers); status != 200 || state["enabled"] != true {
		t.Fatalf("offline webhook edit: %d %v", status, state)
	}
	station.offline.Store(false)
	if status, state := do("GET", "/settings", "", nil); status != 200 || state["active"] != true {
		t.Fatalf("reconnected: %d %v", status, state)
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
	station.offline.Store(true)
	if status, state := do("PUT", "/settings", `{"enabled":false}`, headers); status != 200 || state["enabled"] != false || state["active"] != false {
		t.Fatalf("turning off while disconnected: %d %v", status, state)
	}
}

func TestWatchReconstruction(t *testing.T) {
	var got map[string]any
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"code":0}`))
	}))
	defer hook.Close()
	station := &fakeTerra{}
	server, err := New(Options{Manager: mustManager(t), DataDir: t.TempDir(), Terra: station})
	if err != nil {
		t.Fatal(err)
	}
	server.watchInterval = time.Millisecond
	_ = server.link.SetSettings(terralink.Settings{Enabled: true, WebhookURL: hook.URL})
	steps := map[string][]string{"ok": {"running", "running", "ok"}, "bad": {"running", "fail"}}
	calls := map[string]int{}
	station.onLookup = func(_ context.Context, name string) (*terra.Status, error) {
		seq := steps[name]
		st := seq[min(calls[name], len(seq)-1)]
		calls[name]++
		m := terra.Mission{Name: name}
		m.Reconstruction3D.Status, m.Reconstruction3D.Progress = st, float64(calls[name]*30)
		return &terra.Status{Exists: true, Missions: []terra.Mission{m}}, nil
	}
	for _, run := range []string{"ok", "bad"} {
		_, _ = server.link.Apply(terralink.Event{Run: run, TaskID: "2798", Env: "https://env", Node: "claim", State: "succeeded"})
		target := &terraWatch{Name: run}
		server.watching.Store(run, target)
		server.watchReconstruction(run, target)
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
	s, err := New(Options{Manager: mustManager(t), DataDir: t.TempDir(), Terra: &fakeTerra{done: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.link.SetSettings(terralink.Settings{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	defer h.Close()
	status, receipt := postJSON(t, h.URL+"/api/terra-link/terra", map[string]string{"name": "Survey A", "photos": photoBatch(t, "a", "b"), "client": "survey-app"})
	if status != 200 || receipt["run"] == nil || receipt["missionId"] != float64(1) || receipt["name"] != "Survey A" {
		t.Fatalf("receipt: %d %+v", status, receipt)
	}
	r, ok := s.link.Find(receipt["run"].(string))
	if !ok || r.State != "succeeded" || r.Client != "survey-app" || len(r.Nodes) != 4 {
		t.Fatalf("standalone run: %+v", r)
	}
}

// fakeTerra simulates the missions of one Terra workstation across bridge invocations.
type fakeTerra struct {
	offline      atomic.Bool
	readyChecked chan struct{}
	onLookup     func(context.Context, string) (*terra.Status, error)
	missions     []*terra.Mission
	submitted    []string
	failAt       map[string]string // mission name -> stage where Terra rejects it after creating the mission
	home         *bool
	done         bool // new missions finish reconstruction at once
}

func (f *fakeTerra) Ready(ctx context.Context) error {
	select {
	case f.readyChecked <- struct{}{}:
	default:
	}
	if f.offline.Load() {
		return fmt.Errorf("session closed")
	}
	return ctx.Err()
}

func (f *fakeTerra) Lookup(ctx context.Context, name string) (*terra.Status, error) {
	if f.onLookup != nil {
		return f.onLookup(ctx, name)
	}
	st := &terra.Status{Missions: []terra.Mission{}}
	for _, m := range f.missions {
		if m.Name == name {
			st.Missions = append(st.Missions, *m)
		}
	}
	st.Exists = len(st.Missions) > 0
	return st, nil
}

// add places a mission that Jinggou did not create, such as one from an earlier version.
func (f *fakeTerra) add(name, status string, queue int) *terra.Mission {
	m := &terra.Mission{MissionID: 9000 + len(f.missions), UUID: fmt.Sprintf("manual-%d", len(f.missions)), Name: name, MissionDir: `D:\Terra\` + name, QueuePosition: queue}
	m.Reconstruction3D.Status = status
	f.missions = append(f.missions, m)
	return m
}

func (f *fakeTerra) Submit(_ context.Context, name, photos string) (*terra.Receipt, error) {
	for _, m := range f.missions {
		if m.Name == name {
			return nil, &terra.Error{Stage: "prepare", Message: "Terra prepare 阶段失败：Terra 中已有同名工程，未改动该工程"}
		}
	}
	f.submitted = append(f.submitted, name)
	id := len(f.submitted)
	m := &terra.Mission{MissionID: id, UUID: fmt.Sprintf("uuid-%d", id), Name: name, MissionDir: `D:\Terra\` + name, QueuePosition: -1}
	f.missions = append(f.missions, m)
	if stage := f.failAt[name]; stage != "" {
		c := *m
		return nil, &terra.Error{Stage: stage, Message: "Terra " + stage + " 阶段失败", Mission: &c}
	}
	m.QueuePosition, m.Reconstruction3D.Status = 0, "running"
	if f.done {
		m.QueuePosition, m.Reconstruction3D.Status = -1, "ok"
	}
	return &terra.Receipt{Mission: *m, State: "queued", Images: 2, Home: f.home}, nil
}

func (f *fakeTerra) mission(id int) *terra.Mission {
	for _, m := range f.missions {
		if m.MissionID == id {
			return m
		}
	}
	return nil
}

func photoBatch(t *testing.T, contents ...string) string {
	t.Helper()
	dir := t.TempDir()
	for i, c := range contents {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("DJI_%04d.JPG", i+1)), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

type terraBench struct {
	t      *testing.T
	server *Server
	url    string
	terra  *fakeTerra
}

func newTerraBench(t *testing.T, dataDir string, terraApp *fakeTerra) *terraBench {
	t.Helper()
	s, err := New(Options{Manager: mustManager(t), DataDir: dataDir, Terra: terraApp})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.link.Watching()) == 0 { // a restarted server's resumed watchers already read the default interval
		s.watchInterval = time.Hour // watchers stay idle; these tests inspect what they follow
	}
	if err = s.link.SetSettings(terralink.Settings{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(h.Close)
	return &terraBench{t, s, h.URL + "/api/terra-link/terra", terraApp}
}

func (b *terraBench) submit(run, name, photos string) (int, map[string]any) {
	b.t.Helper()
	return postJSON(b.t, b.url, map[string]string{"run": run, "taskId": "T-" + name, "name": name, "photos": photos})
}

func (b *terraBench) node(run, key string) terralink.NodeState {
	b.t.Helper()
	r, ok := b.server.link.Find(run)
	if !ok || r.Nodes[key] == nil {
		b.t.Fatalf("run %s has no node %s", run, key)
	}
	return *r.Nodes[key]
}

func (b *terraBench) watched(run string) terraWatch {
	b.t.Helper()
	v, ok := b.server.watching.Load(run)
	if !ok {
		b.t.Fatalf("run %s is not watched", run)
	}
	return *v.(*terraWatch)
}

func writePhoto(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTerraResubmissionReusesOnlyTheSameQueuedBatch(t *testing.T) {
	b := newTerraBench(t, t.TempDir(), &fakeTerra{})
	photos := photoBatch(t, "flight-a-1", "flight-a-2")
	status, first := b.submit("r1", "17_2798", photos)
	if status != 200 || first["state"] != "queued" || first["name"] != "17_2798" || first["requestedName"] != "17_2798" {
		t.Fatalf("first: %d %+v", status, first)
	}
	// A retry of the same batch, from the same or another execution, reuses the queued mission.
	for _, run := range []string{"r1", "r2"} {
		status, again := b.submit(run, "17_2798", photos)
		if status != 200 || again["state"] != "exists" || again["missionId"] != first["missionId"] || again["missionDir"] != first["missionDir"] {
			t.Fatalf("retry %s: %d %+v", run, status, again)
		}
	}
	if len(b.terra.submitted) != 1 {
		t.Fatalf("Terra received %v", b.terra.submitted)
	}
	if w := b.watched("r2"); w != (terraWatch{Name: "17_2798", MissionID: 1, UUID: "uuid-1"}) {
		t.Fatalf("watch %+v", w)
	}
	// Same path, same file names, count and sizes, one photo replaced: a new mission beside the old one.
	writePhoto(t, photos, "DJI_0002.JPG", "flight-b-2")
	status, replaced := b.submit("r3", "17_2798", photos)
	if status != 200 || replaced["state"] != "queued" || replaced["name"] != "17_2798_2" || replaced["missionDir"] != `D:\Terra\17_2798_2` ||
		replaced["batch"].(map[string]any)["digest"] == first["batch"].(map[string]any)["digest"] {
		t.Fatalf("replaced: %d %+v", status, replaced)
	}
	if !strings.Contains(b.node("r3", "terraCreate").Message, "未改动原工程") {
		t.Fatalf("create node %+v", b.node("r3", "terraCreate"))
	}
	if w := b.watched("r3"); w.Name != "17_2798_2" || w.MissionID != 2 {
		t.Fatalf("watch %+v", w)
	}
	// Each batch keeps resolving to its own mission while both are in flight.
	if _, again := b.submit("r4", "17_2798", photos); again["missionId"] != float64(2) {
		t.Fatalf("replaced batch retry %+v", again)
	}
	writePhoto(t, photos, "DJI_0002.JPG", "flight-a-2")
	if _, again := b.submit("r5", "17_2798", photos); again["missionId"] != float64(1) || again["state"] != "exists" {
		t.Fatalf("original batch retry %+v", again)
	}
	if !slices.Equal(b.terra.submitted, []string{"17_2798", "17_2798_2"}) {
		t.Fatalf("Terra received %v", b.terra.submitted)
	}
}

func TestTerraNeverReusesUnverifiedOrUnfinishedMissions(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *fakeTerra, b *terraBench, photos string)
	}{
		{"mission from a version without batch records", func(f *fakeTerra, _ *terraBench, _ string) { f.add("A", "running", 0) }},
		{"finished mission without batch records", func(f *fakeTerra, _ *terraBench, _ string) { f.add("A", "ok", -1) }},
		{"half-finished import", func(f *fakeTerra, b *terraBench, photos string) {
			f.failAt = map[string]string{"A": "import"}
			if status, _ := b.submit("earlier", "A", photos); status != http.StatusBadGateway {
				b.t.Fatalf("import failure: %d", status)
			}
			if n := b.node("earlier", "terraImport"); n.State != "failed" {
				b.t.Fatalf("import node %+v", n)
			}
			f.failAt = nil
		}},
		{"queued and later failed reconstruction", func(f *fakeTerra, b *terraBench, photos string) {
			_, r := b.submit("earlier", "A", photos)
			f.mission(int(r["missionId"].(float64))).Reconstruction3D.Status = "fail"
			f.mission(int(r["missionId"].(float64))).QueuePosition = -1
		}},
		{"stopped mission still visible in queue", func(f *fakeTerra, b *terraBench, photos string) {
			_, r := b.submit("earlier", "A", photos)
			m := f.mission(int(r["missionId"].(float64)))
			m.Reconstruction3D.Status, m.QueuePosition = "stopped", 0
		}},
		{"queued and dropped from a restarted Terra queue", func(f *fakeTerra, b *terraBench, photos string) {
			_, r := b.submit("earlier", "A", photos)
			f.mission(int(r["missionId"].(float64))).Reconstruction3D.Status = ""
			f.mission(int(r["missionId"].(float64))).QueuePosition = -1
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeTerra{}
			b := newTerraBench(t, t.TempDir(), f)
			photos := photoBatch(t, "one", "two")
			tc.setup(f, b, photos)
			before := map[int]terra.Mission{}
			for _, m := range f.missions {
				before[m.MissionID] = *m
			}
			status, r := b.submit("retry", "A", photos)
			if status != 200 || r["state"] != "queued" || r["name"] != "A_2" {
				t.Fatalf("retry: %d %+v", status, r)
			}
			for id, m := range before {
				if *f.mission(id) != m {
					t.Fatalf("mission %d changed: %+v", id, *f.mission(id))
				}
			}
		})
	}
}

func TestTerraBatchEvidenceSurvivesRestart(t *testing.T) {
	data := t.TempDir()
	f := &fakeTerra{}
	b := newTerraBench(t, data, f)
	photos := photoBatch(t, "one", "two")
	_, first := b.submit("r1", "A", photos)
	restarted := newTerraBench(t, data, f)
	if w := restarted.watched("r1"); w != (terraWatch{Name: "A", MissionID: 1, UUID: "uuid-1"}) {
		t.Fatalf("resumed watch %+v", w)
	}
	if _, again := restarted.submit("r2", "A", photos); again["state"] != "exists" || again["missionId"] != first["missionId"] {
		t.Fatalf("after restart %+v", again)
	}
}

func TestTerraQueuedWithoutReturningHome(t *testing.T) {
	home := false
	f := &fakeTerra{home: &home}
	b := newTerraBench(t, t.TempDir(), f)
	photos := photoBatch(t, "one")
	status, r := b.submit("r1", "A", photos)
	if status != 200 || r["state"] != "queued" || r["home"] != false {
		t.Fatalf("queued: %d %+v", status, r)
	}
	if n := b.node("r1", "terraSubmit"); n.State != "succeeded" || !strings.Contains(n.Message, "未能自动返回首页") {
		t.Fatalf("submit node %+v", n)
	}
	if _, again := b.submit("r2", "A", photos); again["state"] != "exists" || len(f.submitted) != 1 {
		t.Fatalf("retry %+v, Terra received %v", again, f.submitted)
	}
}

func TestTerraDuplicateNamesResolveByMissionIdentity(t *testing.T) {
	f := &fakeTerra{}
	b := newTerraBench(t, t.TempDir(), f)
	photos := photoBatch(t, "one")
	_, first := b.submit("r1", "A", photos)
	f.add("A", "running", 1) // an operator creates another mission with the same name
	if _, again := b.submit("r2", "A", photos); again["missionId"] != first["missionId"] {
		t.Fatalf("retry %+v", again)
	}
	s := b.server
	target, _ := s.watching.Load("r1")
	f.mission(1).Reconstruction3D.Status = "ok"
	last := -1
	if done, failure := s.pollReconstruction(context.Background(), "r1", target.(*terraWatch), &last); !done || failure != "" || b.node("r1", "reconstruct").State != "succeeded" {
		t.Fatalf("identified watch: %t %q %+v", done, failure, b.node("r1", "reconstruct"))
	}
	// A run recorded before missions were identified cannot tell the two apart.
	_, _ = s.link.Apply(terralink.Event{Run: "legacy", TaskID: "T", Node: "reconstruct", State: "running", Detail: map[string]any{"name": "A"}})
	legacy := &terraWatch{Name: "A"}
	s.watching.Store("legacy", legacy)
	if done, failure := s.pollReconstruction(context.Background(), "legacy", legacy, &last); !done || !strings.Contains(failure, "2 个同名工程") {
		t.Fatalf("legacy watch: %t %q", done, failure)
	}
}

func TestTerraExecutionFollowsItsNewestMission(t *testing.T) {
	f := &fakeTerra{}
	b := newTerraBench(t, t.TempDir(), f)
	photos := photoBatch(t, "one")
	b.submit("r1", "A", photos)
	old := b.watched("r1")
	oldToken, _ := b.server.watching.Load("r1")
	writePhoto(t, photos, "DJI_0001.JPG", "other")
	b.submit("r1", "A", photos)
	if w := b.watched("r1"); w == old || w.Name != "A_2" {
		t.Fatalf("watch %+v", w)
	}
	last := -1
	if done, failure := b.server.pollReconstruction(context.Background(), "r1", oldToken.(*terraWatch), &last); !done || failure != "" {
		t.Fatalf("superseded watcher: %t %q", done, failure)
	}
	if n := b.node("r1", "reconstruct"); n.State != "running" || n.Detail["name"] != "A_2" {
		t.Fatalf("reconstruct %+v", n)
	}
	// The next submission reuses an already finished mission. Its predecessor may still be asleep.
	f.mission(2).Reconstruction3D.Status = "ok"
	b.submit("r1", "A", photos)
	if done, failure := b.server.pollReconstruction(context.Background(), "r1", oldToken.(*terraWatch), &last); !done || failure != "" || b.node("r1", "reconstruct").State != "succeeded" {
		t.Fatalf("stale watcher reopened a finished run: %t %q", done, failure)
	}
}

func TestTerraUnavailableWithoutWorkstation(t *testing.T) {
	server, _ := newTestServer(t, Options{DataDir: t.TempDir()})
	base := server.URL + "/api/terra-link"
	if status, state := getJSON(t, base+"/settings"); status != 200 || state["connected"] != false || state["active"] != false {
		t.Fatalf("no workstation: %d %v", status, state)
	}
	if status, _ := getJSON(t, base+"/terra?name=sample"); status != http.StatusServiceUnavailable {
		t.Fatalf("lookup without workstation: %d", status)
	}
}

func TestTerraRechecksAdmissionBeforeCreatingMission(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{{"disabled", http.StatusConflict}, {"disconnected", http.StatusServiceUnavailable}} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeTerra{}
			b := newTerraBench(t, t.TempDir(), f)
			f.onLookup = func(context.Context, string) (*terra.Status, error) {
				if tc.name == "disabled" {
					if err := b.server.link.SetSettings(terralink.Settings{}); err != nil {
						return nil, err
					}
				} else {
					f.offline.Store(true)
				}
				return &terra.Status{}, nil
			}
			if status, res := b.submit("r1", "A", photoBatch(t, "one")); status != tc.status || len(f.submitted) != 0 {
				t.Fatalf("admission: status=%d result=%v missions=%v", status, res, f.submitted)
			}
		})
	}
}

func TestTerraRechecksWhileWaitingForAnotherMission(t *testing.T) {
	station := &fakeTerra{readyChecked: make(chan struct{}, 1)}
	b := newTerraBench(t, t.TempDir(), station)
	photos := photoBatch(t, "one")
	// Hold the same admission lock as a still-running photo import.
	b.server.terraMu.Lock()
	result := make(chan int, 1)
	go func() {
		status, _ := b.submit("queued", "A", photos)
		result <- status
	}()
	select {
	case <-station.readyChecked:
	case <-time.After(5 * time.Second):
		b.server.terraMu.Unlock()
		t.Fatal("submission did not check the connection")
	}
	err := b.server.link.SetSettings(terralink.Settings{Enabled: false})
	b.server.terraMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case status := <-result:
		if status != http.StatusConflict || len(station.submitted) != 0 {
			t.Fatalf("queued submission: %d, missions %v", status, station.submitted)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("queued submission did not return")
	}
}

func TestTerraDisconnectDuringExistingMissionLookup(t *testing.T) {
	station := &fakeTerra{done: true}
	b := newTerraBench(t, t.TempDir(), station)
	photos := photoBatch(t, "one")
	if status, _ := b.submit("original", "A", photos); status != http.StatusOK {
		t.Fatalf("initial submission: %d", status)
	}
	station.onLookup = func(context.Context, string) (*terra.Status, error) {
		station.offline.Store(true)
		return &terra.Status{Missions: []terra.Mission{*station.mission(1)}}, nil
	}
	if status, _ := b.submit("retry", "A", photos); status != http.StatusServiceUnavailable || len(station.submitted) != 1 {
		t.Fatalf("reuse after disconnect: %d, missions %v", status, station.submitted)
	}
}

func TestTerraFingerprintFailureLeavesTerraAlone(t *testing.T) {
	f := &fakeTerra{}
	b := newTerraBench(t, t.TempDir(), f)
	if status, _ := b.submit("r1", "A", t.TempDir()); status != http.StatusBadRequest || len(f.submitted) != 0 {
		t.Fatalf("empty directory: %d %v", status, f.submitted)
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
