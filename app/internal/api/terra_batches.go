package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/muq9738/uav-tools/app/internal/terra"
)

// terraBatchRecord ties a Terra mission that Jinggou created to the requested name and the photo
// batch it imported. State is "queued" once Terra accepted the mission into its reconstruction
// queue, or "failed" with the failing Stage when the mission was left half finished.
type terraBatchRecord struct {
	Requested  string      `json:"requested"`
	Name       string      `json:"name"`
	MissionID  int         `json:"missionId"`
	UUID       string      `json:"uuid"`
	MissionDir string      `json:"missionDir"`
	Photos     string      `json:"photos"`
	Batch      terra.Batch `json:"batch"`
	Images     int         `json:"images,omitempty"`
	Run        string      `json:"run"`
	State      string      `json:"state"`
	Stage      string      `json:"stage,omitempty"`
	At         time.Time   `json:"at"`
}

func (r terraBatchRecord) identifies(m terra.Mission) bool {
	return r.MissionID != 0 && r.UUID != "" && m.MissionID == r.MissionID && m.UUID == r.UUID
}

const maxTerraBatchRecords = 2000

func (s *Server) terraBatchesPath() string {
	return filepath.Join(s.options.DataDir, "terra-link", "batches.json")
}

// readTerraBatches returns the records oldest first. Callers hold terraMu.
func (s *Server) readTerraBatches() ([]terraBatchRecord, error) {
	data, err := os.ReadFile(s.terraBatchesPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var records []terraBatchRecord
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, err
	}
	return records, nil
}

// recordTerraBatch appends one record atomically. Callers hold terraMu.
func (s *Server) recordTerraBatch(rec terraBatchRecord) error {
	records, err := s.readTerraBatches()
	if err != nil {
		return err
	}
	records = append(records, rec)
	records = records[max(0, len(records)-maxTerraBatchRecords):]
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	path := s.terraBatchesPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func terraNameCandidate(requested string, i int) string {
	if i == 1 {
		return requested
	}
	return fmt.Sprintf("%s_%d", requested, i)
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

// placeTerraBatch reuses the mission that an earlier submission of the same requested name and
// photo batch queued, while Terra still has it queued, reconstructing or reconstructed. Otherwise
// it creates a mission under the first name that no Terra mission carries. Existing missions —
// half finished, failed, stopped, from another batch or without batch evidence — stay untouched.
// The warning is set when Terra accepted the mission but its batch record could not be saved.
// Callers hold terraMu.
func (s *Server) placeTerraBatch(ctx context.Context, run, requested, photos string, batch terra.Batch) (receipt *terra.Receipt, warning string, err error) {
	records, err := s.readTerraBatches()
	if err != nil {
		return nil, "", fmt.Errorf("无法读取 Terra 批次记录：%w", err)
	}
	probed := map[string]*terra.Status{}
	probe := func(name string) (*terra.Status, error) {
		if st, ok := probed[name]; ok {
			return st, nil
		}
		st, err := s.options.Terra.Lookup(ctx, name)
		if err != nil {
			return nil, err
		}
		probed[name] = st
		return st, nil
	}
	for i := len(records) - 1; i >= 0; i-- {
		rec := records[i]
		if rec.State != "queued" || rec.Requested != requested || rec.Batch.Digest != batch.Digest {
			continue
		}
		st, err := probe(rec.Name)
		if err != nil {
			return nil, "", err
		}
		for _, m := range st.Missions {
			if rec.identifies(m) && reconstructionLive(m) {
				if err := s.requireTerraTakeover(ctx); err != nil {
					return nil, "", err
				}
				return &terra.Receipt{Mission: m, State: "exists", Images: rec.Images, RequestedName: requested, Batch: &batch}, "", nil
			}
		}
	}
	var name string
	for i := 1; ; i++ {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		name = terraNameCandidate(requested, i)
		st, err := probe(name)
		if err != nil {
			return nil, "", err
		}
		if len(st.Missions) == 0 {
			break
		}
	}
	rec := terraBatchRecord{Requested: requested, Name: name, Photos: photos, Batch: batch, Run: run, At: time.Now()}
	if err := s.requireTerraTakeover(ctx); err != nil {
		return nil, "", err
	}
	receipt, err = s.options.Terra.Submit(ctx, name, photos)
	if err != nil {
		var te *terra.Error
		if errors.As(err, &te) && te.Mission != nil {
			rec.State, rec.Stage = "failed", te.Stage
			rec.MissionID, rec.UUID, rec.MissionDir = te.Mission.MissionID, te.Mission.UUID, te.Mission.MissionDir
			_ = s.recordTerraBatch(rec) // the failure is reported either way; this record is informational
		}
		return nil, "", err
	}
	rec.State, rec.Images = "queued", receipt.Images
	rec.MissionID, rec.UUID, rec.MissionDir = receipt.MissionID, receipt.UUID, receipt.MissionDir
	if err := s.recordTerraBatch(rec); err != nil {
		warning = "批次记录保存失败，重复提交将另建工程：" + err.Error()
	}
	receipt.RequestedName, receipt.Batch = requested, &batch
	return receipt, warning, nil
}
