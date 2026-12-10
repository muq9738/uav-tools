package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/muq9738/uav-tools/app/internal/terralink"
)

var (
	errTerraDisabled    = errors.New("Terra 接管已关闭")
	errTerraUnavailable = errors.New("未连接 DJI Terra")
)

// Enabled is the operator's saved choice. Older codev clients interpret false as an
// explicit request to use the Python GUI. A lost connection must not change that choice.
type terraSettings struct {
	terralink.Settings
	Connected       bool   `json:"connected"`
	Active          bool   `json:"active"`
	ConnectionError string `json:"connectionError,omitempty"`
}

func (s *Server) checkTerraReady(ctx context.Context) error {
	if s.options.Terra == nil {
		return fmt.Errorf("%w：没有可用的本机 Terra 接口", errTerraUnavailable)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := s.options.Terra.Ready(ctx); err != nil {
		return fmt.Errorf("%w：%v", errTerraUnavailable, err)
	}
	return nil
}

func terraSettingsWithConnection(settings terralink.Settings, err error) terraSettings {
	state := terraSettings{Settings: settings, Connected: err == nil, Active: settings.Enabled && err == nil}
	if err != nil {
		state.ConnectionError = err.Error()
	}
	return state
}

func (s *Server) currentTerraSettings(ctx context.Context) terraSettings {
	err := s.checkTerraReady(ctx)
	return terraSettingsWithConnection(s.link.Settings(), err)
}

func (s *Server) updateTerraSettings(w http.ResponseWriter, r *http.Request, link *terralink.Store) {
	var patch struct {
		Enabled    *bool   `json:"enabled"`
		WebhookURL *string `json:"webhookUrl"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "设置参数无效")
		return
	}
	s.terraSettingsMu.Lock()
	defer s.terraSettingsMu.Unlock()
	settings := link.Settings()
	readyErr := s.checkTerraReady(r.Context())
	if patch.Enabled != nil {
		if *patch.Enabled && !settings.Enabled && readyErr != nil {
			writeError(w, http.StatusServiceUnavailable, readyErr.Error())
			return
		}
		settings.Enabled = *patch.Enabled
	}
	if patch.WebhookURL != nil {
		settings.WebhookURL = *patch.WebhookURL
	}
	if err := link.SetSettings(settings); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, terraSettingsWithConnection(link.Settings(), readyErr))
}

func (s *Server) requireTerraTakeover(ctx context.Context) error {
	if !s.link.Settings().Enabled {
		return errTerraDisabled
	}
	if err := s.checkTerraReady(ctx); err != nil {
		return err
	}
	// An operator can turn off takeover while the session is answering the probe.
	if !s.link.Settings().Enabled {
		return errTerraDisabled
	}
	return ctx.Err()
}

func terraAdmissionStatus(err error) int {
	switch {
	case errors.Is(err, errTerraDisabled):
		return http.StatusConflict
	case errors.Is(err, errTerraUnavailable):
		return http.StatusServiceUnavailable
	default:
		return http.StatusRequestTimeout
	}
}
