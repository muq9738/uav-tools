// Package terra submits visible-light reconstruction tasks to a running DJI Terra desktop
// without mouse, keyboard, window focus or native dialogs (see bridge.js).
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

//go:embed bridge.js
var bridge []byte

// ImportTimeout bounds how long Terra may spend enumerating photos and reading EXIF.
const ImportTimeout = 30 * time.Minute

// Mission identifies a Terra reconstruction mission and its current 3D reconstruction state.
type Mission struct {
	MissionID        int    `json:"missionId"`
	UUID             string `json:"uuid"`
	Name             string `json:"name"`
	MissionDir       string `json:"missionDir"`
	QueuePosition    int    `json:"queuePosition"`
	Reconstruction3D struct {
		Status   string  `json:"status"`
		Code     int     `json:"code"`
		Progress float64 `json:"progress"`
	} `json:"reconstruction3d"`
	OSGBMetadata bool `json:"osgbMetadata,omitempty"`
}

// Receipt is returned once Terra has accepted the task into its local reconstruction queue.
// State is "queued" for a new submission or "exists" when a mission with the same name already exists.
type Receipt struct {
	Mission
	Run    string `json:"run,omitempty"`
	State  string `json:"state"`
	Images int    `json:"images,omitempty"`
}

// Status reports the missions named name (normally zero or one).
type Status struct {
	Exists   bool      `json:"exists"`
	Missions []Mission `json:"missions"`
	Page     any       `json:"page"`
	Popups   []string  `json:"popups"`
}

type failure struct {
	OK      bool     `json:"ok"`
	Stage   string   `json:"stage"`
	Error   string   `json:"error"`
	Popups  []string `json:"popups"`
	Home    *bool    `json:"home"` // set when recovery was attempted after a submission failure
	Mission          // filled when Terra already created the mission before failing
}

// Error reports which bridge stage failed: bridge, prepare, create, import or start.
// Mission is set when Terra had already created the mission.
type Error struct {
	Stage   string
	Message string
	Mission *Mission
}

func (e *Error) Error() string { return e.Message }

// Submit creates a visible-light mission named name, imports photos and starts reconstruction.
func Submit(ctx context.Context, name, photos string) (*Receipt, error) {
	var r Receipt
	err := run(ctx, &r, "submit", "--name", name, "--photos", photos, "--import-timeout", strconv.Itoa(int(ImportTimeout/time.Second)))
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// Lookup returns the Terra missions with the given name and whether their OSGB metadata exists.
func Lookup(ctx context.Context, name string) (*Status, error) {
	var s Status
	if err := run(ctx, &s, "status", "--name", name); err != nil {
		return nil, err
	}
	return &s, nil
}

func run(ctx context.Context, result any, args ...string) error {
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
		return fmt.Errorf("无法运行 Terra 后台组件：%w", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		return errors.New("Terra 后台组件没有返回结果")
	}
	var f failure
	if err := json.Unmarshal(data, &f); err != nil {
		return fmt.Errorf("Terra 后台组件返回无效结果：%w", err)
	}
	if !f.OK {
		msg := "Terra " + f.Stage + " 阶段失败：" + f.Error
		if len(f.Popups) > 0 {
			msg += "（" + strings.Join(f.Popups, "；") + "）"
		}
		e := &Error{Stage: f.Stage}
		if f.MissionID != 0 {
			msg += fmt.Sprintf("，已创建任务 %s（missionId %d），请勿重复提交", f.Name, f.MissionID)
			e.Mission = &f.Mission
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
	return json.Unmarshal(data, result)
}
