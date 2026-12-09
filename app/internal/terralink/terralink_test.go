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
		{Run: "c1", TaskID: "2798", Env: "https://aicadprod-server.chintanneng.com", Name: "17_2798", Source: "oss", Node: "claim", State: "succeeded"},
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
	if run.State != "succeeded" || run.EndedAt == nil {
		t.Fatalf("normal end should succeed, got %s", run.State)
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
	if len(runs) != 2 || runs[1].TaskID != "2798" || runs[1].Nodes["photoParams"].State != "fallback" || runs[1].EndedAt == nil {
		t.Fatalf("runs not persisted: %+v", runs)
	}
}

func TestAlertSendsCodevCard(t *testing.T) {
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
	if got["msg_type"] != "interactive" {
		t.Fatalf("payload %+v", got)
	}
	card := got["card"].(map[string]any)
	content := card["body"].(map[string]any)["elements"].([]any)[0].(map[string]any)["content"].(string)
	want := "\n**告警名称:** <font color='orange'>大疆智图建模失败</font>\n**告警内容:**\n• 报错环境：https://aicadprod-server.chintanneng.com\n• 报错ID：2798\n• 具体信息：Terra 重建失败"
	if content != want || card["header"].(map[string]any)["title"].(map[string]any)["content"] != "大疆智图告警通知" {
		t.Fatalf("card content %q", content)
	}
	reply = `{"code":19001,"msg":"param invalid"}`
	if a := s.Alert(context.Background(), "c1", "e", "2798", "y"); a.Webhook != "failed" || !strings.Contains(a.Error, "19001") {
		t.Fatalf("rejected webhook not reported: %+v", a)
	}
	if n := len(s.Runs()[0].Alerts); n != 3 {
		t.Fatalf("alerts recorded: %d", n)
	}
}
