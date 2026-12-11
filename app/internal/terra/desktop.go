package terra

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/muq9738/uav-tools/app/internal/process"
)

// bridge drives a running DJI Terra 5.0.2 desktop from its own bundled Node runtime without
// mouse, keyboard, window focus or native dialogs.
//
//go:embed bridge.js
var bridge []byte

// Desktop connects to DJI Terra running in the current Windows session.
type Desktop struct{}

// Ready reports whether the Terra main process is running. It does not attach to Terra,
// so the frequent connection checks neither open the inspector nor touch the current project.
func (Desktop) Ready(context.Context) error {
	_, _, err := findTerra()
	return err
}

// Lookup returns the Terra missions with the given name and whether their OSGB metadata exists.
func (Desktop) Lookup(ctx context.Context, name string) (*Status, error) {
	var s Status
	if err := runBridge(ctx, &s, "status", "--name", name); err != nil {
		return nil, err
	}
	return &s, nil
}

// Submit creates a visible-light mission named name, imports photos and starts reconstruction.
func (Desktop) Submit(ctx context.Context, name, photos string) (*Receipt, error) {
	var r Receipt
	err := runBridge(ctx, &r, "submit", "--name", name, "--photos", photos, "--import-timeout", strconv.Itoa(int(ImportTimeout/time.Second)))
	if err != nil {
		return nil, err
	}
	return &r, nil
}

type bridgeFailure struct {
	OK      bool     `json:"ok"`
	Stage   string   `json:"stage"`
	Error   string   `json:"error"`
	Popups  []string `json:"popups"`
	Home    *bool    `json:"home"` // set when recovery was attempted after a submission failure
	Mission          // filled when Terra already created the mission before failing
}

func runBridge(ctx context.Context, result any, args ...string) error {
	pid, exe, err := findTerra()
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "jinggou-terra-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	script := filepath.Join(dir, "bridge.js")
	out := filepath.Join(dir, "result.json")
	if err := os.WriteFile(script, bridge, 0o600); err != nil {
		return err
	}
	args = append([]string{script}, append(args, "--pid", strconv.Itoa(pid), "--out", out)...)
	cmd := process.CommandContext(ctx, exe, args...)
	cmd.Env = append(os.Environ(), "ELECTRON_RUN_AS_NODE=1")
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("无法运行 Terra 连接组件：%w", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		return errors.New("Terra 连接组件没有返回结果")
	}
	var f bridgeFailure
	if err := json.Unmarshal(data, &f); err != nil {
		return fmt.Errorf("Terra 连接组件返回无效结果：%w", err)
	}
	if !f.OK {
		return f.err()
	}
	return json.Unmarshal(data, result)
}

func (f bridgeFailure) err() *Error {
	msg := "Terra " + f.Stage + " 阶段失败：" + f.Error
	if len(f.Popups) > 0 {
		msg += "（" + strings.Join(f.Popups, "；") + "）"
	}
	e := &Error{Stage: f.Stage}
	if f.MissionID != 0 {
		msg += fmt.Sprintf("，已创建任务 %s（missionId %d），请勿重复提交", f.Name, f.MissionID)
		mission := f.Mission
		e.Mission = &mission
	}
	if f.Home != nil {
		if *f.Home {
			msg += "。Terra 已返回首页"
		} else {
			msg += "。Terra 未能自动返回首页，请处理当前界面后再接单"
		}
	}
	e.Message = msg
	return e
}
