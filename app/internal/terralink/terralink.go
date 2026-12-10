// Package terralink stores third-party execution records and DJI Terra reconstruction status.
package terralink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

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

// Run stores one execution. The caller supplies its workflow and Jinggou records Terra stages.
type Run struct {
	ID             string                `json:"id"`
	TaskID         string                `json:"taskId"`
	Env            string                `json:"env"`
	Name           string                `json:"name"`
	Client         string                `json:"client,omitempty"`
	SourceLabel    string                `json:"sourceLabel,omitempty"`
	Topology       []NodeDef             `json:"topology,omitempty"`
	Source         string                `json:"source,omitempty"`
	State          string                `json:"state"`
	EndedAt        *time.Time            `json:"endedAt,omitempty"`
	FinishedAt     *time.Time            `json:"finishedAt,omitempty"`     // 整体终态时间；EndedAt 仅表示调用方结束。
	TimingRecorded bool                  `json:"timingRecorded,omitempty"` // 已处理计时，防止重复上报为历史未知值补出时间。
	EndError       string                `json:"endError,omitempty"`
	CreatedAt      time.Time             `json:"createdAt"`
	UpdatedAt      time.Time             `json:"updatedAt"`
	Nodes          map[string]*NodeState `json:"nodes"`
	Alerts         []Alert               `json:"alerts,omitempty"`
}

// Event 更新本次执行的节点。End 为 true 表示调用方已结束本次执行。
// 此时 Node 可为空，Message 为异常结束的原因。
type Event struct {
	Run         string         `json:"run"`
	TaskID      string         `json:"taskId"`
	Env         string         `json:"env"`
	Name        string         `json:"name"`
	SourceLabel string         `json:"sourceLabel"`
	Client      string         `json:"client"`
	Topology    []NodeDef      `json:"topology"`
	Source      string         `json:"source"`
	Node        string         `json:"node"`
	State       string         `json:"state"`
	Message     string         `json:"message"`
	Detail      map[string]any `json:"detail"`
	End         bool           `json:"end"`
}

const maxRuns = 300

// Store 保存配置与最近的执行记录，所有方法可并发调用。
type Store struct {
	mu       sync.Mutex
	dir      string
	settings Settings
	runs     []*Run // 最新在前
	client   *http.Client
	// now 返回当前时间；测试可替换得更慢或更快，生产代码使用 time.Now。
	now func() time.Time
}

// Open 从 dir 读取已有配置与执行记录。
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, client: &http.Client{Timeout: 15 * time.Second}, now: time.Now}
	if err := readJSON(filepath.Join(dir, "settings.json"), &s.settings); err != nil {
		return nil, err
	}
	if err := readJSON(filepath.Join(dir, "runs.json"), &s.runs); err != nil {
		return nil, err
	}
	for _, run := range s.runs {
		if !run.TimingRecorded {
			if run.FinishedAt == nil {
				run.FinishedAt = inferFinishedAt(run)
			}
			run.TimingRecorded = true
		}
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
	for i := range out {
		if len(out[i].Topology) == 0 {
			out[i].Topology = observedTopology(&out[i])
		}
	}
	return out
}

// Watching returns active reconstruction missions to resume tracking after a restart.
func (s *Store) Watching() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string)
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
		if !nodeKey.MatchString(ev.Node) {
			return Run{}, fmt.Errorf("无效节点标识 %q", ev.Node)
		}
		if !nodeStates[ev.State] {
			return Run{}, fmt.Errorf("未知节点状态 %q", ev.State)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	index := slices.IndexFunc(s.runs, func(r *Run) bool { return r.ID == ev.Run })
	now := s.now()
	run := &Run{ID: ev.Run}
	if index >= 0 {
		data, err := json.Marshal(s.runs[index])
		if err != nil {
			return Run{}, err
		}
		if err := json.Unmarshal(data, run); err != nil {
			return Run{}, err
		}
	} else if strings.TrimSpace(ev.TaskID) == "" {
		return Run{}, errors.New("新执行记录需要 taskId")
	} else {
		run.CreatedAt = now
	}
	if run.Nodes == nil {
		run.Nodes = map[string]*NodeState{}
	}
	ev.Client, ev.TaskID = strings.TrimSpace(ev.Client), strings.TrimSpace(ev.TaskID)
	if (run.Client != "" && ev.Client != "" && run.Client != ev.Client) || (run.TaskID != "" && ev.TaskID != "" && run.TaskID != ev.TaskID) {
		return Run{}, errors.New("执行标识已被其他任务占用")
	}
	if ev.Topology != nil {
		defs, err := declaredTopology(ev.Topology)
		if err != nil {
			return Run{}, err
		}
		if index >= 0 && !slices.Equal(run.Topology, defs) {
			return Run{}, errors.New("拓扑需在首次上报时声明")
		}
		run.Topology = defs
	}
	if ev.Node != "" && len(run.Topology) > 0 && !slices.ContainsFunc(run.Topology, func(n NodeDef) bool { return n.Key == ev.Node }) {
		return Run{}, fmt.Errorf("拓扑中没有节点 %q", ev.Node)
	}
	for dst, src := range map[*string]string{&run.TaskID: ev.TaskID, &run.Env: ev.Env, &run.Name: ev.Name, &run.Source: ev.Source, &run.Client: ev.Client, &run.SourceLabel: ev.SourceLabel} {
		if src = strings.TrimSpace(src); src != "" {
			*dst = src
		}
	}
	if ev.End && ev.Node == "" {
		run.EndedAt, run.EndError = &now, strings.TrimSpace(ev.Message)
		return s.storeRun(index, run)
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
	return s.storeRun(index, run)
}

// Install a new snapshot only after it was saved. Readers may then use it without the lock.
func (s *Store) storeRun(index int, run *Run) (Run, error) {
	run.UpdatedAt = s.now()
	run.TimingRecorded = true
	run.State = deriveState(run)
	switch {
	case run.State == "running":
		run.FinishedAt = nil
	case index < 0 || deriveState(s.runs[index]) != run.State:
		run.FinishedAt = &run.UpdatedAt
	}
	next := slices.Clone(s.runs)
	if index >= 0 {
		next[index] = run
	} else {
		next = append([]*Run{run}, next[:min(len(next), maxRuns-1)]...)
	}
	if err := writeJSON(filepath.Join(s.dir, "runs.json"), next); err != nil {
		return Run{}, err
	}
	s.runs = next
	return *run, nil
}

func (s *Store) find(id string) *Run {
	for _, r := range s.runs {
		if r.ID == id {
			return r
		}
	}
	return nil
}

// A caller can finish submitting before Terra finishes reconstructing.
func deriveState(r *Run) string {
	running := false
	for _, n := range r.Nodes {
		if n.State == "failed" {
			return "failed"
		}
		running = running || n.State == "running"
	}
	switch {
	case r.EndError != "":
		return "failed"
	case r.EndedAt != nil && !running:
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

// Alert records the error and delivers it to the configured receiver.
func (s *Store) Alert(ctx context.Context, run, env, taskID, message string) Alert {
	a := Alert{At: s.now(), Message: message, Webhook: "off"}
	if hook := s.Settings().WebhookURL; hook != "" {
		event := webhookEvent{Event: "terra-link.error", Run: run, Env: env, TaskID: taskID, Message: message, At: a.At}
		if err := s.sendWebhook(ctx, hook, event); err != nil {
			a.Webhook, a.Error = "failed", err.Error()
		} else {
			a.Webhook = "sent"
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, original := range s.runs {
		if original.ID == run {
			r := *original
			r.Alerts = append(slices.Clone(original.Alerts), a)
			_, _ = s.storeRun(i, &r)
			break
		}
	}
	return a
}
