package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/muq9738/uav-tools/app/internal/terra"
	"github.com/muq9738/uav-tools/app/internal/terralink"
)

func localTerraRequest(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(peer).IsLoopback() {
		return false
	}
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") || origin.Host != r.Host {
		return false
	}
	host := origin.Hostname()
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

// localClient allows native clients on this machine and the same-origin local interface.
func localClient(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(peer).IsLoopback() {
		return false
	}
	return r.Header.Get("Origin") == "" || localTerraRequest(r)
}

// terraLinkRoutes exposes the Terra connection, execution events and notifications to local clients.
func (s *Server) terraLinkRoutes(mux *http.ServeMux) {
	const base = "/api/terra-link"
	handle := func(pattern string, settings bool, fn func(http.ResponseWriter, *http.Request, *terralink.Store)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if s.link == nil {
				writeError(w, http.StatusNotImplemented, "智图联动不可用：景构未配置数据目录")
				return
			}
			if settings && !LocalSettingsRequest(r) {
				writeError(w, http.StatusForbidden, "请在本机景构窗口中修改智图联动设置")
				return
			}
			if !settings && !localClient(r) {
				writeError(w, http.StatusForbidden, "智图联动接口只接受本机请求")
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			fn(w, r, s.link)
		})
	}
	handle("GET "+base, false, func(w http.ResponseWriter, r *http.Request, link *terralink.Store) {
		writeJSON(w, http.StatusOK, map[string]any{"settings": s.currentTerraSettings(r.Context()), "nodes": terralink.Nodes, "runs": link.Runs()})
	})
	handle("GET "+base+"/settings", false, func(w http.ResponseWriter, r *http.Request, link *terralink.Store) {
		writeJSON(w, http.StatusOK, s.currentTerraSettings(r.Context()))
	})
	handle("PUT "+base+"/settings", true, s.updateTerraSettings)
	handle("POST "+base+"/webhook-test", true, func(w http.ResponseWriter, r *http.Request, link *terralink.Store) {
		var v struct {
			WebhookURL string `json:"webhookUrl"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&v)
		if err := link.SendTest(r.Context(), v.WebhookURL); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"state": "sent"})
	})
	handle("POST "+base+"/events", false, func(w http.ResponseWriter, r *http.Request, link *terralink.Store) {
		var ev terralink.Event
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&ev); err != nil {
			writeError(w, http.StatusBadRequest, "节点参数无效")
			return
		}
		if terralink.IsTerraNode(ev.Node) {
			writeError(w, http.StatusBadRequest, "Terra 内置节点由景构根据实际重建状态更新")
			return
		}
		run, err := link.Apply(ev)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, run)
	})
	handle("POST "+base+"/alerts", false, func(w http.ResponseWriter, r *http.Request, link *terralink.Store) {
		var v struct {
			Run     string `json:"run"`
			Env     string `json:"env"`
			TaskID  string `json:"taskId"`
			Message string `json:"message"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&v); err != nil || strings.TrimSpace(v.Message) == "" {
			writeError(w, http.StatusBadRequest, "报错参数无效")
			return
		}
		writeJSON(w, http.StatusOK, link.Alert(r.Context(), v.Run, v.Env, v.TaskID, v.Message))
	})
	handle("POST "+base+"/terra", false, s.handleTerraSubmit)
	handle("GET "+base+"/terra", false, func(w http.ResponseWriter, r *http.Request, link *terralink.Store) {
		name := strings.TrimSpace(r.URL.Query().Get("name"))
		if name == "" {
			writeError(w, http.StatusBadRequest, "缺少任务名称")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		if err := s.checkTerraReady(ctx); err != nil {
			writeError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		s.terraMu.Lock()
		status, err := s.options.Terra.Lookup(ctx, name)
		s.terraMu.Unlock()
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, status)
	})
}

// handleTerraSubmit 在联动开启时由景构后台完成 Terra 建工程、导入照片、开始重建，并把三个节点写入同一执行记录。
// 同名工程仍在排队、重建或已完成时沿用；失败、停止或导入中断的工程保持不动，另建带序号的工程。
func (s *Server) handleTerraSubmit(w http.ResponseWriter, r *http.Request, link *terralink.Store) {
	receipt, observation := s.queueTerra(w, r, link)
	if receipt == nil {
		return // queueTerra already wrote the error response.
	}
	if observation != nil {
		timer := time.NewTimer(s.receiptWindow)
		defer timer.Stop()
		select {
		case failure := <-observation:
			if failure != "" {
				writeError(w, http.StatusBadGateway, failure)
				return
			}
		case <-timer.C:
		case <-r.Context().Done():
			return
		}
	}
	writeJSON(w, http.StatusOK, receipt)
}

// queueTerra releases the desktop lock before the HTTP handler waits for an early result.
func (s *Server) queueTerra(w http.ResponseWriter, r *http.Request, link *terralink.Store) (accepted *terra.Receipt, observation <-chan string) {
	var req struct {
		Run    string `json:"run"`
		TaskID string `json:"taskId"`
		Client string `json:"client"`
		Name   string `json:"name"`
		Photos string `json:"photos"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "任务参数无效")
		return
	}
	req.Run = strings.TrimSpace(req.Run)
	mark := func(node, state, message string, detail map[string]any) {
		if req.Run != "" {
			_, _ = link.Apply(terralink.Event{Run: req.Run, Node: node, State: state, Message: message, Detail: detail})
		}
	}
	reject := func(status int, message string) {
		mark("terraCreate", "failed", message, nil)
		writeError(w, status, message)
	}
	if err := s.requireTerraTakeover(r.Context()); err != nil {
		writeError(w, terraAdmissionStatus(err), err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || strings.ContainsAny(req.Name, `<>:"/\|?*`) || strings.ContainsAny(req.Name, "\r\n\x00") || req.Name == "." || req.Name == ".." {
		reject(http.StatusBadRequest, "请输入有效的任务名称")
		return
	}
	req.Photos = filepath.Clean(strings.TrimSpace(req.Photos))
	if !filepath.IsAbs(req.Photos) {
		reject(http.StatusBadRequest, "请提供照片目录的绝对路径")
		return
	}
	if entries, err := os.ReadDir(req.Photos); err != nil {
		reject(http.StatusBadRequest, "无法访问照片目录")
		return
	} else if len(entries) == 0 {
		reject(http.StatusBadRequest, "照片目录为空")
		return
	}
	s.terraMu.Lock() // Terra 前端同一时间只能操作一个任务，排队等待而不是拒绝。
	defer s.terraMu.Unlock()
	if err := s.requireTerraTakeover(r.Context()); err != nil {
		writeError(w, terraAdmissionStatus(err), err.Error())
		return
	}
	standalone := req.Run == ""
	if standalone {
		req.Run = rand.Text()
	}
	start := terralink.Event{Run: req.Run, Client: req.Client, TaskID: req.TaskID, Node: "terraCreate", State: "running",
		Detail: map[string]any{"name": req.Name}}
	if _, exists := link.Find(req.Run); !exists {
		start.Name, start.Client, start.TaskID = req.Name, req.Client, req.TaskID
		if strings.TrimSpace(start.TaskID) == "" {
			start.TaskID = req.Name
		}
	}
	started, err := link.Apply(start)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if standalone {
		defer func() { _, _ = link.Apply(terralink.Event{Run: req.Run, End: true}) }()
	}
	// A client that disconnects must not cut Terra off mid-import; the outcome is still recorded.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), terra.ImportTimeout+5*time.Minute)
	defer cancel()
	receipt, err := s.placeTerraMission(ctx, req.Name, req.Photos)
	if err != nil {
		node := "terraCreate"
		var te *terra.Error
		if errors.As(err, &te) {
			switch te.Stage {
			case "import":
				node = "terraImport"
			case "start":
				node = "terraSubmit"
			}
			if node != "terraCreate" {
				mark("terraCreate", "succeeded", "", missionDetail(te.Mission))
			}
			if node == "terraSubmit" {
				mark("terraImport", "succeeded", "", nil)
			}
		}
		mark(node, "failed", err.Error(), nil)
		if errors.Is(err, errTerraDisabled) || errors.Is(err, errTerraUnavailable) {
			writeError(w, terraAdmissionStatus(err), err.Error())
			return
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "Terra 操作超时，请检查 Terra 中的任务状态")
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	receipt.Run = req.Run
	created := "已创建"
	switch {
	case receipt.State == "exists":
		created = "沿用已提交的工程 " + receipt.Name
	case receipt.Name != req.Name:
		created = fmt.Sprintf("已创建 %s；%s 已有不能沿用的工程，未改动原工程", receipt.Name, req.Name)
	}
	mark("terraCreate", "succeeded", created, missionDetail(&receipt.Mission))
	if receipt.State == "exists" {
		mark("terraImport", "skipped", "沿用已导入的工程", nil)
		mark("terraSubmit", "skipped", "沿用已提交的工程，重建状态 "+receipt.Reconstruction3D.Status, nil)
	} else {
		mark("terraImport", "succeeded", "", map[string]any{"images": receipt.Images})
		submitted := "已进入 Terra 建模队列"
		if receipt.Home != nil && !*receipt.Home {
			submitted += "。Terra 未能自动返回首页，请处理当前界面后再接单"
		}
		mark("terraSubmit", "succeeded", submitted, map[string]any{"queuePosition": receipt.QueuePosition})
	}
	identity := missionDetail(&receipt.Mission)
	switch receipt.Reconstruction3D.Status {
	case "fail", "stopped":
		s.watching.Delete(req.Run)
		failure := "工程的重建状态为 " + receipt.Reconstruction3D.Status
		mark("reconstruct", "failed", failure, identity)
		if started.Client == "codev" {
			writeError(w, http.StatusBadGateway, failure)
			return
		}
	case "ok":
		s.watching.Delete(req.Run)
		mark("reconstruct", "succeeded", "Terra 中该工程已重建完成", identity)
	default:
		// Both a new receipt and a reusable nonterminal mission have proven queue acceptance.
		mark("reconstruct", "running", "等待 Terra 三维重建", identity)
		// Older Codev workers only check directories after a successful HTTP receipt.
		// A new head-of-queue mission may already have left the queue during submission.
		early := started.Client == "codev" && receipt.State == "queued" && receipt.QueuePosition <= 0 && receipt.Images > 0 && receipt.Images <= 5
		observation = s.startWatching(req.Run, receipt.Name, early)
	}
	return receipt, observation
}

// placeTerraMission checks requested, requested_2, … in order. It reuses the first mission that
// Terra still has queued, reconstructing or reconstructed, and submits under the first unused name.
// Failed, stopped, half-imported and ambiguous same-name missions stay untouched. Callers hold terraMu.
func (s *Server) placeTerraMission(ctx context.Context, requested, photos string) (*terra.Receipt, error) {
	for i := 1; ; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := requested
		if i > 1 {
			name = fmt.Sprintf("%s_%d", requested, i)
		}
		st, err := s.options.Terra.Lookup(ctx, name)
		if err != nil {
			return nil, err
		}
		switch {
		case len(st.Missions) == 0:
			return s.options.Terra.Submit(ctx, name, photos)
		case len(st.Missions) == 1 && reconstructionLive(st.Missions[0]):
			return &terra.Receipt{Mission: st.Missions[0], State: "exists"}, nil
		}
	}
}

// reconstructionLive reports whether Terra has the mission queued, reconstructing or reconstructed.
func reconstructionLive(m terra.Mission) bool {
	switch m.Reconstruction3D.Status {
	case "fail", "stopped":
		return false
	case "ok", "running":
		return true
	default:
		return m.QueuePosition >= 0
	}
}

// terraWatch is the Terra mission an execution follows. Executions recorded before v0.6.30
// carry only the name and follow it while the name identifies exactly one mission.
type terraWatch struct {
	Name      string
	MissionID int
	UUID      string
}

func (t terraWatch) matches(m terra.Mission) bool {
	if t.MissionID == 0 && t.UUID == "" {
		return true
	}
	return m.MissionID == t.MissionID && m.UUID == t.UUID
}

// watchTarget reads the mission identity that the reconstruct node recorded for name.
func (s *Server) watchTarget(run, name string) terraWatch {
	t := terraWatch{Name: name}
	r, ok := s.link.Find(run)
	if !ok || r.Nodes["reconstruct"] == nil || r.Nodes["reconstruct"].Detail["name"] != name {
		return t
	}
	detail := r.Nodes["reconstruct"].Detail
	t.UUID, _ = detail["uuid"].(string)
	switch id := detail["missionId"].(type) {
	case int:
		t.MissionID = id
	case float64: // reloaded from runs.json
		t.MissionID = int(id)
	}
	return t
}

// startWatching follows one mission per execution. Repeated submissions of the same mission share
// its watcher; when an execution moves to another mission, the previous watcher stops writing.
func (s *Server) startWatching(run, name string, early bool) <-chan string {
	t := new(terraWatch)
	*t = s.watchTarget(run, name)
	for {
		prev, loaded := s.watching.LoadOrStore(run, t)
		if !loaded {
			break
		}
		if *prev.(*terraWatch) == *t {
			return nil
		}
		if s.watching.CompareAndSwap(run, prev, t) {
			break
		}
	}
	var observation chan string
	if early {
		observation = make(chan string, 1)
	}
	go func() {
		defer s.watching.CompareAndDelete(run, t)
		s.watchReconstruction(run, t, observation)
	}()
	return observation
}

// superseded reports whether the execution now follows another mission. Callers hold terraMu,
// under which submissions hand an execution to a new mission.
func (s *Server) superseded(run string, t *terraWatch) bool {
	cur, ok := s.watching.Load(run)
	return !ok || cur != t
}

// watchReconstruction 跟踪 Terra 三维重建并写入 reconstruct 节点。
// 重建失败、停止或工程消失时记录错误并通知 webhook。
func (s *Server) watchReconstruction(run string, t *terraWatch, observation chan<- string) {
	last := -1
	earlyDeadline := time.Now().Add(s.receiptWindow)
	for deadline := time.Now().Add(72 * time.Hour); time.Now().Before(deadline); {
		interval := s.watchInterval
		if observation != nil {
			if left := time.Until(earlyDeadline); left > 0 {
				interval = min(interval, 5*time.Second, left)
			} else {
				observation = nil
			}
		}
		time.Sleep(interval)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		s.terraMu.Lock()
		done, failure := s.pollReconstruction(ctx, run, t, &last)
		s.terraMu.Unlock()
		cancel()
		if observation != nil && done {
			observation <- failure
		}
		if failure != "" {
			if r, ok := s.link.Find(run); ok {
				s.link.Alert(context.Background(), run, r.Env, r.TaskID, failure)
			}
		}
		if done {
			return
		}
	}
	s.terraMu.Lock()
	defer s.terraMu.Unlock()
	if !s.superseded(run, t) {
		_, _ = s.link.Apply(terralink.Event{Run: run, Node: "reconstruct", State: "failed", Message: "72 小时内未等到 Terra 三维重建结束"})
	}
}

// pollReconstruction updates the reconstruct node once. failure is set when the webhook should be alerted.
func (s *Server) pollReconstruction(ctx context.Context, run string, t *terraWatch, last *int) (done bool, failure string) {
	if s.superseded(run, t) {
		return true, ""
	}
	mark := func(state, message string) {
		_, _ = s.link.Apply(terralink.Event{Run: run, Node: "reconstruct", State: state, Message: message})
	}
	status, err := s.options.Terra.Lookup(ctx, t.Name)
	if err != nil {
		return false, "" // Terra 或景构暂时不可用时继续等待
	}
	var found []terra.Mission
	for _, m := range status.Missions {
		if t.matches(m) {
			found = append(found, m)
		}
	}
	switch {
	case len(found) == 0:
		failure = fmt.Sprintf("Terra 中找不到工程（任务名称：%s）", t.Name)
	case len(found) > 1:
		failure = fmt.Sprintf("Terra 中有 %d 个同名工程，无法确定要跟踪的工程（任务名称：%s）", len(found), t.Name)
	default:
		switch job := found[0].Reconstruction3D; job.Status {
		case "ok":
			mark("succeeded", "三维重建完成")
			return true, ""
		case "fail", "stopped":
			failure = fmt.Sprintf("Terra 三维重建%s（任务名称：%s）", map[string]string{"fail": "失败", "stopped": "已停止"}[job.Status], t.Name)
		default:
			if s.sfmRemovedAllImages(run, found[0]) {
				failure = fmt.Sprintf("Terra 空三失败（2012），所有重建影像均被剔除，未生成模型（任务名称：%s）", t.Name)
				break
			}
			if p := int(job.Progress); p != *last {
				*last = p
				mark("running", fmt.Sprintf("三维重建 %d%%", p))
			}
			return false, ""
		}
	}
	mark("failed", failure)
	return true, failure
}

func missionDetail(m *terra.Mission) map[string]any {
	if m == nil || m.MissionID == 0 {
		return nil
	}
	return map[string]any{"missionId": m.MissionID, "uuid": m.UUID, "name": m.Name, "missionDir": m.MissionDir}
}
