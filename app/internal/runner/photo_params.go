package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/muq9738/uav-tools/app/internal/jobs"
)

func (e *Exec) photoParams(ctx context.Context, spec jobs.Spec, sink jobs.Sink) (jobs.Result, error) {
	failed := jobs.Result{ExitCode: 1}
	features := e.Features()
	if !features.PhotoParams {
		return failed, errors.New("当前转换器不支持图片补参")
	}
	parent := filepath.Dir(spec.Output)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return failed, err
	}
	stage, err := os.MkdirTemp(parent, ".photo-params-")
	if err != nil {
		return failed, err
	}
	defer os.RemoveAll(stage)
	args := []string{"--photo-params", spec.Input, stage, spec.Output}
	if spec.ForceGimbal {
		args = append(args, "--force-gimbal")
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(child, features.Path, args...)
	configureCommand(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return failed, err
	}
	if err = cmd.Start(); err != nil {
		return failed, err
	}
	sink.Log("info", "正在读取照片元数据并生成 POS")
	var report json.RawMessage
	scanner := bufio.NewScanner(pipe)
	for scanner.Scan() {
		var msg struct {
			Done, Total int
			ReportPath  string
		}
		if err = json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			break
		}
		if msg.ReportPath != "" {
			report = append(json.RawMessage(nil), scanner.Bytes()...)
			continue
		}
		sink.Progress(jobs.Progress{Stage: "photo-params", Done: msg.Done, Total: msg.Total, Unit: "photos", Source: "native"})
	}
	if err == nil {
		err = scanner.Err()
	}
	if err != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return failed, ctx.Err()
	}
	if err != nil {
		return failed, err
	}
	if waitErr != nil {
		return failed, fmt.Errorf("图片补参失败: %w %s", waitErr, strings.TrimSpace(stderr.String()))
	}
	if len(report) == 0 {
		return failed, errors.New("图片补参未返回结果")
	}
	for _, name := range []string{"uav-report.json", "POS_residual_of_camera.csv"} {
		info, err := os.Stat(filepath.Join(stage, name))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return failed, fmt.Errorf("缺少补参产物 %s", name)
		}
	}
	// Windows cannot rename a directory over an empty directory. Remove only an empty target.
	if st, err := os.Lstat(spec.Output); err == nil {
		if !st.IsDir() {
			return failed, errors.New("输出位置已被占用")
		}
		if err := os.Remove(spec.Output); err != nil {
			return failed, err
		}
	} else if !os.IsNotExist(err) {
		return failed, err
	}
	if err = os.Rename(stage, spec.Output); err != nil {
		return failed, err
	}
	return jobs.Result{Report: report}, nil
}
