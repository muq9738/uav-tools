package terralink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type webhookEvent struct {
	Event   string    `json:"event"`
	Run     string    `json:"run,omitempty"`
	Env     string    `json:"env,omitempty"`
	TaskID  string    `json:"taskId,omitempty"`
	Message string    `json:"message"`
	At      time.Time `json:"at"`
}

func (s *Store) SendTest(ctx context.Context, hook string) error {
	if hook = strings.TrimSpace(hook); hook == "" {
		hook = s.Settings().WebhookURL
	}
	if hook == "" {
		return errors.New("请先填写 webhook 地址")
	}
	return s.sendWebhook(ctx, hook, webhookEvent{Event: "terra-link.test", Message: "景构智图联动 webhook 测试", At: time.Now()})
}

// Keep existing robot URLs working at the transport boundary. Other HTTP receivers get the event unchanged.
func (s *Store) sendWebhook(ctx context.Context, hook string, event webhookEvent) error {
	u, err := url.Parse(hook)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("webhook 地址需要是完整的 http(s) URL")
	}
	host := strings.ToLower(u.Hostname())
	robot := (host == "open.feishu.cn" || host == "open.larksuite.com") && strings.HasPrefix(u.Path, "/open-apis/bot/")
	var payload any = event
	if robot {
		title := "智图联动告警"
		if event.Event == "terra-link.test" {
			title = "智图联动 webhook 测试"
		}
		lines := []string{event.Message}
		if event.TaskID != "" {
			lines = append(lines, "任务 ID："+event.TaskID)
		}
		if event.Env != "" {
			lines = append(lines, "环境："+event.Env)
		}
		payload = map[string]any{"msg_type": "interactive", "card": map[string]any{
			"schema": "2.0", "header": map[string]any{"template": "red", "title": map[string]string{"tag": "plain_text", "content": title}},
			"body": map[string]any{"elements": []any{map[string]any{"tag": "markdown", "content": strings.Join(lines, "\n")}}},
		}}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := s.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			return ue.Err
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("webhook 返回 HTTP %d", resp.StatusCode)
	}
	if robot {
		var reply struct {
			Code       *int
			StatusCode *int
			Msg        string
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&reply); err != nil {
			return fmt.Errorf("无法读取机器人回执：%w", err)
		}
		code := reply.Code
		if code == nil {
			code = reply.StatusCode
		}
		if code == nil {
			return errors.New("机器人回执缺少状态码")
		}
		if *code != 0 {
			return fmt.Errorf("机器人拒绝消息（%d）：%s", *code, reply.Msg)
		}
	}
	return nil
}
