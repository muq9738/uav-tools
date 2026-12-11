package api

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/muq9738/uav-tools/app/internal/terra"
)

// Terra 5.0.2 can finish SfM before the desktop assigns a 3D job status.
var sfmAllRemoved = regexp.MustCompile(`^\[([^\]]+)\]\[E\]TerraSDK\([^)]+\)\s+Error:\s*2012,\s*Global SFM\. All reconstructed imgs are removed\.$`)

func (s *Server) sfmRemovedAllImages(run string, m terra.Mission) bool {
	if m.QueuePosition >= 0 || (m.Reconstruction3D.Status != "undefined" && m.Reconstruction3D.Status != "") || !filepath.IsAbs(m.MissionDir) {
		return false
	}
	r, ok := s.link.Find(run)
	if !ok {
		return false
	}
	since := r.CreatedAt
	// Reusing a queued mission marks terraSubmit skipped and restarts terraCreate's
	// timer. Its SDK error may already have been written before the retry.
	create, submit := r.Nodes["terraCreate"], r.Nodes["terraSubmit"]
	if submit != nil && submit.State == "succeeded" && create != nil && create.StartedAt != nil {
		since = *create.StartedAt
	}
	file, err := os.Open(filepath.Join(m.MissionDir, "models", "pc", "0", "SDK_Log.txt"))
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return false
	}
	// An older error followed by another attempt or a success is not terminal.
	tail := make([]byte, min(info.Size(), 4096))
	if _, err := file.ReadAt(tail, info.Size()-int64(len(tail))); err != nil {
		return false
	}
	tail = bytes.TrimSpace(tail)
	last := tail[bytes.LastIndexByte(tail, '\n')+1:]
	match := sfmAllRemoved.FindSubmatch(bytes.TrimPrefix(last, []byte{0xef, 0xbb, 0xbf}))
	if match == nil {
		return false
	}
	at, err := time.ParseInLocation("2006-01-02:15.04.05.000", string(match[1]), time.Local)
	return err == nil && !at.Before(since.Truncate(time.Millisecond))
}
