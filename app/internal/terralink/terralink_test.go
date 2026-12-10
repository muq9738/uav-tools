package terralink

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRunStateAndPersistence(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(Event{Run: "c1", Node: "claim", State: "succeeded"}); err == nil {
		t.Fatal("new run without taskId accepted")
	}
	steps := []Event{
		{Run: "c1", TaskID: "2798", Client: "survey-app", Env: "https://survey.example", Name: "17_2798", Source: "archive", Topology: []NodeDef{{Key: "claim", Label: "领取", Phase: "输入"}, {Key: "photoParams", Label: "预处理", Phase: "输入"}, {Key: "reconstruct"}, {Key: "resultWriteback", Label: "登记", Phase: "结果"}}, Node: "claim", State: "succeeded"},
		{Run: "c1", Node: "photoParams", State: "fallback", Message: "补参失败，使用原图"},
		{Run: "c1", Node: "reconstruct", State: "running", Message: "三维重建 10%", Detail: map[string]any{"name": "17_2798"}},
	}
	for _, ev := range steps {
		run, err := s.Apply(ev)
		if err != nil {
			t.Fatal(err)
		}
		if run.State != "running" {
			t.Fatalf("after %s: state %s", ev.Node, run.State)
		}
	}
	first := s.Runs()[0].Nodes["reconstruct"].StartedAt
	run, _ := s.Apply(Event{Run: "c1", Node: "reconstruct", State: "running", Message: "三维重建 50%"})
	if !run.Nodes["reconstruct"].StartedAt.Equal(*first) || run.Nodes["reconstruct"].Detail["name"] != "17_2798" {
		t.Fatalf("progress update reset the node: %+v", run.Nodes["reconstruct"])
	}
	if w := s.Watching(); w["c1"] != "17_2798" {
		t.Fatalf("watching %v", w)
	}
	run, _ = s.Apply(Event{Run: "c1", End: true})
	if run.State != "running" || run.EndedAt == nil {
		t.Fatalf("reconstruction still running: %+v", run)
	}
	run, _ = s.Apply(Event{Run: "c1", Node: "reconstruct", State: "succeeded"})
	if run.State != "succeeded" {
		t.Fatalf("finished reconstruction: %s", run.State)
	}
	run, _ = s.Apply(Event{Run: "c1", Node: "resultWriteback", State: "failed", Message: "业务状态 9"})
	if run.State != "failed" {
		t.Fatalf("failed node should fail run, got %s", run.State)
	}
	if run, _ = s.Apply(Event{Run: "c2", TaskID: "1", Node: "claim", State: "succeeded"}); run.State != "running" {
		t.Fatal(run.State)
	}
	if run, _ = s.Apply(Event{Run: "c2", End: true, Message: "LostClaimError: 认领已失效"}); run.State != "failed" || run.EndError == "" {
		t.Fatalf("abnormal end should fail: %+v", run)
	}
	if _, err := s.Apply(Event{Run: "c1", Node: "nope", State: "running"}); err == nil {
		t.Fatal("unknown node accepted")
	}
	if _, err := s.Apply(Event{Run: "c1", Node: "", State: "running"}); err == nil {
		t.Fatal("empty node without end accepted")
	}
	if err := s.SetSettings(Settings{Enabled: true, WebhookURL: "ftp://x"}); err == nil {
		t.Fatal("non-http webhook accepted")
	}
	if err := s.SetSettings(Settings{Enabled: true, WebhookURL: " https://open.feishu.cn/hook/x "}); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Settings(); !got.Enabled || got.WebhookURL != "https://open.feishu.cn/hook/x" {
		t.Fatalf("settings not persisted: %+v", got)
	}
	runs := again.Runs()
	if len(runs) != 2 || runs[1].Client != "survey-app" || runs[1].Topology[0].Label != "领取" || runs[1].TaskID != "2798" || runs[1].Nodes["photoParams"].State != "fallback" || runs[1].EndedAt == nil {
		t.Fatalf("runs not persisted: %+v", runs)
	}
}

func TestAlertSendsWebhookEvent(t *testing.T) {
	var got map[string]any
	reply := `{"code":0,"msg":"success"}`
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		io.WriteString(w, reply)
	}))
	defer hook.Close()
	s, _ := Open(t.TempDir())
	_, _ = s.Apply(Event{Run: "c1", TaskID: "2798", Node: "claim", State: "succeeded"})
	if a := s.Alert(context.Background(), "c1", "https://env", "2798", "x"); a.Webhook != "off" {
		t.Fatalf("alert without webhook: %+v", a)
	}
	_ = s.SetSettings(Settings{WebhookURL: hook.URL})
	a := s.Alert(context.Background(), "c1", "https://aicadprod-server.chintanneng.com", "2798", "Terra 重建失败")
	if a.Webhook != "sent" {
		t.Fatalf("alert: %+v", a)
	}
	if got["event"] != "terra-link.error" || got["run"] != "c1" || got["message"] != "Terra 重建失败" || got["taskId"] != "2798" {
		t.Fatalf("event: %+v", got)
	}
	// A generic receiver defines its own response schema. HTTP 2xx acknowledges the event.
	reply = `{"code":19001}`
	if a := s.Alert(context.Background(), "c1", "e", "2798", "y"); a.Webhook != "sent" {
		t.Fatalf("generic response: %+v", a)
	}
	if err := s.SendTest(context.Background(), ""); err != nil || got["event"] != "terra-link.test" {
		t.Fatalf("test event: %+v %v", got, err)
	}
	if n := len(s.Runs()[0].Alerts); n != 3 {
		t.Fatalf("alerts recorded: %d", n)
	}
}

type webhookTransport func(*http.Request) (*http.Response, error)

func (f webhookTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSavedRobotReceiverAndLegacyRun(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const hook = "https://open.feishu.cn/open-apis/bot/v2/hook/test"
	if err := s.SetSettings(Settings{WebhookURL: hook}); err != nil {
		t.Fatal(err)
	}
	reply := `{"code":0}`
	s.client.Transport = webhookTransport(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Type string `json:"msg_type"`
			Card json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Type != "interactive" || !strings.Contains(string(body.Card), "example") {
			t.Fatalf("robot request: %+v %v", body, err)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	_, err = s.Apply(Event{Run: "old", TaskID: "123", Node: "legacyStep", State: "succeeded"})
	if err != nil {
		t.Fatal(err)
	}
	if a := s.Alert(context.Background(), "old", "", "123", "example"); a.Webhook != "sent" {
		t.Fatal(a)
	}
	reply = `{"StatusCode":19001}`
	if a := s.Alert(context.Background(), "old", "", "123", "example"); a.Webhook != "failed" || !strings.Contains(a.Error, "19001") {
		t.Fatal(a)
	}
	restored, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if r := restored.Runs()[0]; r.Topology[0].Key != "legacyStep" || len(r.Topology) != 1+len(Nodes) {
		t.Fatal(r.Topology)
	}
}

func TestTopologyValidation(t *testing.T) {
	s, _ := Open(t.TempDir())
	for _, topology := range [][]NodeDef{{{Key: "x"}}, {{Key: "a b", Label: "one", Phase: "start"}}, {{Key: "terraCreate"}, {Key: "terraCreate"}}} {
		if _, err := s.Apply(Event{Run: "r", TaskID: "1", Node: "terraCreate", State: "running", Topology: topology}); err == nil || len(s.Runs()) != 0 {
			t.Fatalf("accepted invalid topology: %+v", topology)
		}
	}
	ev := Event{Run: "r", TaskID: "1", Node: "ingest", State: "running", Topology: []NodeDef{{Key: "ingest", Label: "Read", Phase: "Input"}, {Key: "terraCreate", Label: "override", Phase: "override"}}}
	for i := 0; i < 2; i++ {
		r, err := s.Apply(ev)
		if err != nil || r.Topology[1] != Nodes[0] {
			t.Fatalf("canonical topology: %+v %v", r.Topology, err)
		}
	}
	ev.Topology[0].Label = "changed"
	if _, err := s.Apply(ev); err == nil {
		t.Fatal("altered run topology")
	}
}
