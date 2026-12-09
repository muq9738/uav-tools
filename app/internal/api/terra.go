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
		writeJSON(w, http.StatusOK, map[string]any{"settings": link.Settings(), "nodes": terralink.Nodes, "runs": link.Runs()})
	})
	handle("GET "+base+"/settings", false, func(w http.ResponseWriter, r *http.Request, link *terralink.Store) {
		writeJSON(w, http.StatusOK, link.Settings())
	})
	handle("PUT "+base+"/settings", true, func(w http.ResponseWriter, r *http.Request, link *terralink.Store) {
		var v terralink.Settings
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&v); err != nil {
			writeError(w, http.StatusBadRequest, "设置参数无效")
			return
		}
		if err := link.SetSettings(v); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, link.Settings())
	})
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
		s.terraMu.Lock()
		status, err := s.lookup(ctx, name)
		s.terraMu.Unlock()
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, status)
	})
}

// handleTerraSubmit 在联动开启时由景构后台完成 Terra 建工程、导入照片、开始重建，并把三个节点写入同一执行记录。
func (s *Server) handleTerraSubmit(w http.ResponseWriter, r *http.Request, link *terralink.Store) {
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
	if !link.Settings().Enabled {
		reject(http.StatusConflict, "智图联动未开启")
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
	if info, err := os.Stat(req.Photos); err != nil || !info.IsDir() {
		reject(http.StatusBadRequest, "无法访问照片目录")
		return
	}
	s.terraMu.Lock() // Terra 前端同一时间只能操作一个任务，排队等待而不是拒绝。
	defer s.terraMu.Unlock()
	standalone := req.Run == ""
	if standalone {
		req.Run = rand.Text()
	}
	start := terralink.Event{Run: req.Run, Client: req.Client, TaskID: req.TaskID, Node: "terraCreate", State: "running", Detail: map[string]any{"name": req.Name}}
	if _, exists := link.Find(req.Run); !exists {
		start.Name, start.Client, start.TaskID = req.Name, req.Client, req.TaskID
		if strings.TrimSpace(start.TaskID) == "" {
			start.TaskID = req.Name
		}
	}
	if _, err := link.Apply(start); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if standalone {
		defer func() { _, _ = link.Apply(terralink.Event{Run: req.Run, End: true}) }()
	}
	ctx, cancel := context.WithTimeout(r.Context(), terra.ImportTimeout+5*time.Minute)
	defer cancel()
	receipt, err := s.submitTerra(ctx, req.Name, req.Photos)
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
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "Terra 操作超时，请检查 Terra 中的任务状态")
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	receipt.Run = req.Run
	created := "已创建"
	if receipt.State == "exists" {
		created = "已存在同名工程，未重复创建"
	}
	mark("terraCreate", "succeeded", created, missionDetail(&receipt.Mission))
	if receipt.State == "exists" {
		mark("terraImport", "skipped", "沿用已有工程", nil)
		mark("terraSubmit", "skipped", "沿用已有工程，重建状态 "+receipt.Reconstruction3D.Status, nil)
	} else {
		mark("terraImport", "succeeded", "", map[string]any{"images": receipt.Images})
		mark("terraSubmit", "succeeded", "已进入 Terra 建模队列", map[string]any{"queuePosition": receipt.QueuePosition})
	}
	switch {
	case receipt.Reconstruction3D.Status == "ok":
		mark("reconstruct", "succeeded", "Terra 中该工程已重建完成", nil)
	case receipt.Reconstruction3D.Status == "running" || receipt.State == "queued":
		mark("reconstruct", "running", "等待 Terra 三维重建", map[string]any{"name": receipt.Name})
		s.startWatching(req.Run, receipt.Name)
	case receipt.Reconstruction3D.Status == "fail" || receipt.Reconstruction3D.Status == "stopped":
		mark("reconstruct", "failed", "已有工程的重建状态为 "+receipt.Reconstruction3D.Status, nil)
	default:
		mark("reconstruct", "skipped", "已有工程未进入重建队列", nil)
	}
	writeJSON(w, http.StatusOK, receipt)
}

// Repeated submissions for the same execution share its progress and failure notification.
func (s *Server) startWatching(run, name string) {
	if _, loaded := s.watching.LoadOrStore(run, name); loaded {
		return
	}
	go func() {
		defer s.watching.Delete(run)
		s.watchReconstruction(run, name)
	}()
}

// watchReconstruction 跟踪 Terra 三维重建并写入 reconstruct 节点。
// 重建失败、停止或工程消失时记录错误并通知 webhook。
func (s *Server) watchReconstruction(run, name string) {
	mark := func(state, message string) {
		_, _ = s.link.Apply(terralink.Event{Run: run, Node: "reconstruct", State: state, Message: message})
	}
	fail := func(message string) {
		mark("failed", message)
		if r, ok := s.link.Find(run); ok {
			s.link.Alert(context.Background(), run, r.Env, r.TaskID, message)
		}
	}
	last := -1
	for deadline := time.Now().Add(72 * time.Hour); time.Now().Before(deadline); {
		time.Sleep(s.watchInterval)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		s.terraMu.Lock()
		status, err := s.lookup(ctx, name)
		s.terraMu.Unlock()
		cancel()
		if err != nil {
			continue // Terra 或景构暂时不可用时继续等待
		}
		if len(status.Missions) == 0 {
			fail(fmt.Sprintf("Terra 中找不到工程（任务名称：%s）", name))
			return
		}
		job := status.Missions[0].Reconstruction3D
		switch job.Status {
		case "ok":
			mark("succeeded", "三维重建完成")
			return
		case "fail", "stopped":
			fail(fmt.Sprintf("Terra 三维重建%s（任务名称：%s）", map[string]string{"fail": "失败", "stopped": "已停止"}[job.Status], name))
			return
		}
		if p := int(job.Progress); p != last {
			last = p
			mark("running", fmt.Sprintf("三维重建 %d%%", p))
		}
	}
	mark("failed", "72 小时内未等到 Terra 三维重建结束")
}

func missionDetail(m *terra.Mission) map[string]any {
	if m == nil || m.MissionID == 0 {
		return nil
	}
	return map[string]any{"missionId": m.MissionID, "uuid": m.UUID, "missionDir": m.MissionDir}
}
