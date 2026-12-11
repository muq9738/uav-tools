// Package terra defines the reconstruction operations and mission data used by Terra Link.
package terra

import (
	"context"
	"time"
)

// Workstation represents the local Terra session. Ready checks that the session can serve
// reconstruction requests without creating a mission or changing the current project.
type Workstation interface {
	Ready(context.Context) error
	Lookup(ctx context.Context, name string) (*Status, error)
	Submit(ctx context.Context, name, photos string) (*Receipt, error)
}

const ImportTimeout = 30 * time.Minute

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

// Receipt identifies the actual Terra mission. State is "queued" for a new submission or
// "exists" when a live mission was reused.
type Receipt struct {
	Mission
	Run    string `json:"run,omitempty"`
	State  string `json:"state"`
	Images int    `json:"images,omitempty"`
	Home   *bool  `json:"home,omitempty"`
}

type Status struct {
	Exists   bool      `json:"exists"`
	Missions []Mission `json:"missions"`
	Page     any       `json:"page"`
	Popups   []string  `json:"popups"`
}

// Error retains the stage and mission identity when Terra rejects an operation.
type Error struct {
	Stage   string
	Message string
	Mission *Mission
}

func (e *Error) Error() string { return e.Message }
