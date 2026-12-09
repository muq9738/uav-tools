// Package terralink 记录 codev 与 DJI Terra 联动（智图联动）的开关、告警 webhook 和每个业务任务的节点状态。
//
// 开关关闭时 codev 保持原有 GUI 流程，景构不接入；开启时 codev 通过景构提交 Terra 重建，
// 并把各节点状态与报错上报到这里。数据以 JSON 文件保存在景构数据目录下。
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
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// NodeDef 描述拓扑中的一个节点。Only 为 oss 或 video 时，该节点只属于对应素材来源。
type NodeDef struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Phase string `json:"phase"`
	Only  string `json:"only,omitempty"`
}

// Nodes 按 codev 8.1 的执行顺序列出节点，景构页面据此绘制拓扑。
// codev 节点对应 main8.1_0.py 中加了 terra_link 装饰器的函数；Terra 节点由景构自己记录。
var Nodes = []NodeDef{
	{"claim", "认领任务", "接单", ""},
	{"download", "下载照片", "素材", "oss"},
	{"frames", "下载视频并抽帧", "素材", "video"},
	{"photoParams", "照片补参", "素材", ""},
	{"inputCheck", "照片数量检查", "素材", ""},
	{"terraCreate", "创建 Terra 工程", "Terra", ""},
	{"terraImport", "导入照片", "Terra", ""},
	{"terraSubmit", "提交重建", "Terra", ""},
	{"reconstruct", "三维重建", "Terra", ""},
	{"modelUpload", "上传模型成果", "成果", ""},
	{"framesPublish", "发布抽帧照片", "成果", "video"},
	{"resultWriteback", "回写建模结果", "成果", ""},
	{"tiles", "OSGB 转 3D Tiles", "切片", ""},
	{"tilesUpload", "上传 3D Tiles", "切片", ""},
	{"tilesWriteback", "回写切片结果", "切片", ""},
}

var nodeKeys = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range Nodes {
		m[n.Key] = true
	}
	return m
}()

var nodeStates = map[string]bool{"pending": true, "running": true, "succeeded": true, "failed": true, "skipped": true, "fallback": true}

// Settings 是智图联动页面的配置。
type Settings struct {
	Enabled    bool   `json:"enabled"`
	WebhookURL string `json:"webhookUrl"`
}

// NodeState 是某次执行中一个节点的状态。
type NodeState struct {
	State      string         `json:"state"`
	Message    string         `json:"message,omitempty"`
	Detail     map[string]any `json:"detail,omitempty"`
	StartedAt  *time.Time     `json:"startedAt,omitempty"`
	FinishedAt *time.Time     `json:"finishedAt,omitempty"`
}

// Alert 记录一次报错通知及 webhook 发送结果（sent、failed 或 off）。
type Alert struct {
	At      time.Time `json:"at"`
	Message string    `json:"message"`
	Webhook string    `json:"webhook"`
	Error   string    `json:"error,omitempty"`
}

// Run 是 codev 对一个业务任务的一次认领执行；ID 使用 codev 的认领凭证 claimId。
type Run struct {
	ID        string                `json:"id"`
	TaskID    string                `json:"taskId"`
	Env       string                `json:"env"`
	Name      string                `json:"name"`
	Source    string                `json:"source,omitempty"`
	State     string                `json:"state"`
	EndedAt   *time.Time            `json:"endedAt,omitempty"`
	EndError  string                `json:"endError,omitempty"`
	CreatedAt time.Time             `json:"createdAt"`
	UpdatedAt time.Time             `json:"updatedAt"`
	Nodes     map[string]*NodeState `json:"nodes"`
	Alerts    []Alert               `json:"alerts,omitempty"`
}

// Event 是 codev 或景构对某个节点的状态上报。End 为 true 表示 codev 结束了本次执行，
// 此时 Node 可为空，Message 为异常结束的原因。
type Event struct {
	Run     string         `json:"run"`
	TaskID  string         `json:"taskId"`
	Env     string         `json:"env"`
	Name    string         `json:"name"`
	Source  string         `json:"source"`
	Node    string         `json:"node"`
	State   string         `json:"state"`
	Message string         `json:"message"`
	Detail  map[string]any `json:"detail"`
	End     bool           `json:"end"`
}

const maxRuns = 300

// Store 保存配置与最近的执行记录，所有方法可并发调用。
type Store struct {
	mu       sync.Mutex
	dir      string
	settings Settings
	runs     []*Run // 最新在前
	client   *http.Client
}

// Open 从 dir 读取已有配置与执行记录。
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, client: &http.Client{Timeout: 15 * time.Second}}
	if err := readJSON(filepath.Join(dir, "settings.json"), &s.settings); err != nil {
		return nil, err
	}
	if err := readJSON(filepath.Join(dir, "runs.json"), &s.runs); err != nil {
		return nil, err
	}
	return s, nil
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Settings 返回当前配置。
func (s *Store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// SetSettings 校验并保存配置；webhook 为空表示不发送报错通知。
func (s *Store) SetSettings(v Settings) error {
	v.WebhookURL = strings.TrimSpace(v.WebhookURL)
	if v.WebhookURL != "" {
		u, err := url.Parse(v.WebhookURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return errors.New("webhook 地址需要是完整的 http(s) URL")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := writeJSON(filepath.Join(s.dir, "settings.json"), v); err != nil {
		return err
	}
	s.settings = v
	return nil
}

// Runs 返回最近执行记录的深拷贝，调用方可在锁外读取。
func (s *Store) Runs() []Run {
	s.mu.Lock()
	if len(s.runs) == 0 {
		s.mu.Unlock()
		return []Run{}
	}
	data, err := json.Marshal(s.runs)
	s.mu.Unlock()
	var out []Run
	if err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

// Watching 返回三维重建仍在进行的执行记录及其 Terra 工程名，供景构重启后继续跟踪。
func (s *Store) Watching() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for _, r := range s.runs {
		if n := r.Nodes["reconstruct"]; n != nil && n.State == "running" {
			if name, ok := n.Detail["name"].(string); ok && name != "" {
				out[r.ID] = name
			}
		}
	}
	return out
}

// Apply 写入一个节点状态，必要时新建执行记录，并重新推导整体状态。
func (s *Store) Apply(ev Event) (Run, error) {
	ev.Run = strings.TrimSpace(ev.Run)
	if ev.Run == "" {
		return Run{}, errors.New("缺少执行标识 run")
	}
	if !(ev.End && ev.Node == "") {
		if !nodeKeys[ev.Node] {
			return Run{}, fmt.Errorf("未知节点 %q", ev.Node)
		}
		if !nodeStates[ev.State] {
			return Run{}, fmt.Errorf("未知节点状态 %q", ev.State)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.find(ev.Run)
	now := time.Now()
	if run == nil {
		if strings.TrimSpace(ev.TaskID) == "" {
			return Run{}, errors.New("新执行记录需要 taskId")
		}
		run = &Run{ID: ev.Run, CreatedAt: now, Nodes: map[string]*NodeState{}}
		s.runs = append([]*Run{run}, s.runs...)
		if len(s.runs) > maxRuns {
			s.runs = s.runs[:maxRuns]
		}
	}
	for dst, src := range map[*string]string{&run.TaskID: ev.TaskID, &run.Env: ev.Env, &run.Name: ev.Name, &run.Source: ev.Source} {
		if src = strings.TrimSpace(src); src != "" {
			*dst = src
		}
	}
	if ev.End && ev.Node == "" {
		run.EndedAt, run.EndError = &now, strings.TrimSpace(ev.Message)
		run.UpdatedAt = now
		run.State = deriveState(run)
		return *run, s.saveRuns()
	}
	node := run.Nodes[ev.Node]
	if node == nil {
		node = &NodeState{}
		run.Nodes[ev.Node] = node
	}
	wasRunning := node.State == "running"
	node.State, node.Message = ev.State, strings.TrimSpace(ev.Message)
	if len(ev.Detail) > 0 {
		if node.Detail == nil {
			node.Detail = map[string]any{}
		}
		for k, v := range ev.Detail {
			node.Detail[k] = v
		}
	}
	switch ev.State {
	case "running":
		if !wasRunning || node.StartedAt == nil {
			node.StartedAt = &now
		}
		node.FinishedAt = nil
	case "pending":
		node.StartedAt, node.FinishedAt = nil, nil
	default:
		if node.StartedAt == nil {
			node.StartedAt = &now
		}
		node.FinishedAt = &now
	}
	run.UpdatedAt = now
	run.State = deriveState(run)
	return *run, s.saveRuns()
}

func (s *Store) find(id string) *Run {
	for _, r := range s.runs {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func (s *Store) saveRuns() error {
	return writeJSON(filepath.Join(s.dir, "runs.json"), s.runs)
}

// deriveState：任一节点失败或 codev 异常结束即失败；codev 正常结束即完成；否则进行中。
func deriveState(r *Run) string {
	for _, n := range r.Nodes {
		if n.State == "failed" {
			return "failed"
		}
	}
	switch {
	case r.EndError != "":
		return "failed"
	case r.EndedAt != nil:
		return "succeeded"
	}
	return "running"
}

// Find 返回执行记录的副本。
func (s *Store) Find(id string) (Run, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.find(id); r != nil {
		return *r, true
	}
	return Run{}, false
}

// Alert 记录一次报错；配置了 webhook 时按 codev card_err_msg.py 的卡片格式发送到飞书群机器人。
func (s *Store) Alert(ctx context.Context, run, env, taskID, message string) Alert {
	a := Alert{At: time.Now(), Message: message, Webhook: "off"}
	hook := s.Settings().WebhookURL
	if hook != "" {
		if err := s.sendCard(ctx, hook, ErrorCard(env, taskID, message)); err != nil {
			a.Webhook, a.Error = "failed", err.Error()
		} else {
			a.Webhook = "sent"
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.find(run); r != nil {
		r.Alerts = append(r.Alerts, a)
		r.UpdatedAt = a.At
		_ = s.saveRuns()
	}
	return a
}

// ErrorCard 复刻 card_err_msg.send_error_notification 的飞书卡片（JSON 2.0）；webhook 机器人无法上传截图，因此不含图片。
func ErrorCard(env, taskID, message string) map[string]any {
	return map[string]any{
		"schema": "2.0",
		"config": map[string]any{
			"update_multi": true,
			"style": map[string]any{"text_size": map[string]any{"normal_v2": map[string]any{
				"default": "normal", "pc": "normal", "mobile": "heading",
			}}},
		},
		"body": map[string]any{
			"direction": "vertical",
			"elements": []any{map[string]any{
				"tag":        "markdown",
				"content":    fmt.Sprintf("\n**告警名称:** <font color='orange'>大疆智图建模失败</font>\n**告警内容:**\n• 报错环境：%s\n• 报错ID：%s\n• 具体信息：%s", env, taskID, message),
				"text_align": "left",
				"text_size":  "normal_v2",
				"margin":     "0px 0px 0px 0px",
				"element_id": "wgwCLBV6PQJvglbl4YoR",
			}},
		},
		"header": map[string]any{
			"title":    map[string]any{"tag": "plain_text", "content": "大疆智图告警通知"},
			"subtitle": map[string]any{"tag": "plain_text", "content": ""},
			"template": "red",
			"padding":  "12px 16px 12px 16px",
		},
	}
}

// SendTest 用当前或指定的 webhook 发送一张测试告警卡片。
func (s *Store) SendTest(ctx context.Context, hook string) error {
	if hook = strings.TrimSpace(hook); hook == "" {
		hook = s.Settings().WebhookURL
	}
	if hook == "" {
		return errors.New("请先填写 webhook 地址")
	}
	return s.sendCard(ctx, hook, ErrorCard("景构智图联动", "测试", "这是一条测试告警，用于确认 webhook 可用"))
}

func (s *Store) sendCard(ctx context.Context, hook string, card map[string]any) error {
	body, _ := json.Marshal(map[string]any{"msg_type": "interactive", "card": card})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("webhook 返回 HTTP %d：%s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	// 飞书机器人返回 {"code":0,...}，旧版返回 {"StatusCode":0,...}；非 JSON 响应按 HTTP 状态判断。
	var reply struct {
		Code       *int   `json:"code"`
		StatusCode *int   `json:"StatusCode"`
		Msg        string `json:"msg"`
	}
	if json.Unmarshal(data, &reply) == nil {
		if (reply.Code != nil && *reply.Code != 0) || (reply.Code == nil && reply.StatusCode != nil && *reply.StatusCode != 0) {
			return fmt.Errorf("webhook 拒绝消息：%s", strings.TrimSpace(string(data)))
		}
	}
	return nil
}
