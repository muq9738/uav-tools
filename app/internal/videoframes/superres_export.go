package videoframes

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const neighborRadius = 2

// Decode the union of the selected windows in one pass. At most five decoded
// frames remain live, even when adjacent selected windows overlap.
func exportSuperResolved(ctx context.Context, ff, path, dir string, state *selectionCheckpoint, control Control, progress func(Progress)) (int, error) {
	selected := state.Selector.Selected
	var needed []candidate
	for _, center := range selected {
		start := max(0, center.Index-neighborRadius)
		if len(needed) > 0 {
			start = max(start, needed[len(needed)-1].Index+1)
		}
		for i := start; i <= min(state.NextFrame-1, center.Index+neighborRadius); i++ {
			needed = append(needed, candidate{Index: i})
		}
	}
	chain := "select='" + indices(needed) + "',scale=out_range=full:out_color_matrix=bt601,format=yuv420p"
	script := filepath.Join(dir, "neighbors.txt")
	if err := os.WriteFile(script, []byte(chain), 0600); err != nil {
		return 0, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := append(inputArgs(path), "-v", "error", "-/filter:v", script, "-fps_mode", "passthrough", "-threads", "1", "-color_range", "pc", "-f", "yuv4mpegpipe", "pipe:1")
	cmd := exec.CommandContext(ctx, ff, args...)
	var log bytes.Buffer
	cmd.Stderr = &log
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err = cmd.Start(); err != nil {
		return 0, err
	}
	// Stop the decoder if registration, a pause or a destination write fails.
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()
	r := bufio.NewReaderSize(pipe, 128*1024)
	header, err := r.ReadString('\n')
	if err != nil {
		return 0, fmt.Errorf("读取视频邻帧失败：%w", err)
	}
	var w, h int
	if _, err := fmt.Sscanf(header, "YUV4MPEG2 W%d H%d", &w, &h); err != nil || w < 1 || h < 1 || w > 32767 || h > 32767 || int64(w)*int64(h)*4 > 100_000_000 || !strings.Contains(header, " C420") {
		return 0, fmt.Errorf("不支持的 2× 输出尺寸或像素格式：%s", strings.TrimSpace(header))
	}
	cache := make(map[int]*image.YCbCr)
	next, fused := 0, 0
	for i, center := range selected {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if err := control.pause(state); err != nil {
			return 0, err
		}
		for index := range cache {
			if index < center.Index-neighborRadius {
				delete(cache, index)
			}
		}
		for next < len(needed) && needed[next].Index <= center.Index+neighborRadius {
			line, err := r.ReadString('\n')
			if err != nil || strings.TrimSpace(line) != "FRAME" {
				return 0, fmt.Errorf("未读到第 %d 帧", needed[next].Index)
			}
			frame := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
			for _, plane := range [][]byte{frame.Y, frame.Cb, frame.Cr} {
				if _, err := io.ReadFull(r, plane); err != nil {
					return 0, err
				}
			}
			cache[needed[next].Index] = frame
			next++
		}
		var neighbors []*image.YCbCr
		for j := center.Index - neighborRadius; j <= center.Index+neighborRadius; j++ {
			if f := cache[j]; j != center.Index && f != nil {
				neighbors = append(neighbors, f)
			}
		}
		out, used, err := fuse2x(ctx, cache[center.Index], neighbors)
		if err != nil {
			return 0, err
		}
		file, err := os.Create(filepath.Join(dir, fmt.Sprintf("%08d.jpg", i)))
		if err != nil {
			return 0, err
		}
		err = jpeg.Encode(file, out, &jpeg.Options{Quality: 96})
		closeErr := file.Close()
		if err != nil {
			return 0, err
		}
		if closeErr != nil {
			return 0, closeErr
		}
		if used {
			fused++
		}
		progress(Progress{Phase: "super-resolution", Count: i + 1, Total: len(selected)})
	}
	if err := cmd.Wait(); err != nil {
		return 0, fmt.Errorf("解码邻帧失败：%w %s", err, strings.TrimSpace(log.String()))
	}
	return fused, nil
}
