package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/muq9738/uav-tools/app/internal/terra"
	"github.com/muq9738/uav-tools/app/internal/terralink"
)

func sfmLogLine(at time.Time) string {
	return at.Format("[2006-01-02:15.04.05.000]") + "[E]TerraSDK(5.0.26.0) Error:2012,Global SFM. All reconstructed imgs are removed.\r\n"
}

func TestTerraSFMRequiresCurrentTerminalError(t *testing.T) {
	s := newTerraBench(t, t.TempDir(), &fakeTerra{}).server
	r, err := s.link.Apply(terralink.Event{Run: "flight", TaskID: "2835", Node: "terraCreate", State: "running"})
	if err != nil {
		t.Fatal(err)
	}
	m := terra.Mission{MissionDir: t.TempDir()}
	dir := filepath.Join(m.MissionDir, "models", "pc", "0")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	current := sfmLogLine(time.Now())
	for _, tc := range []struct {
		name, status, text string
		position           int
		failed             bool
	}{
		{"2835", "undefined", strings.Repeat("x", 5000) + "\r\n" + current, -1, true},
		{"still queued", "undefined", current, 0, false},
		{"3D still running", "running", current, -1, false},
		{"previous attempt", "undefined", sfmLogLine(r.CreatedAt.Add(-time.Minute)), -1, false},
		{"subsequent activity", "undefined", current + "[I]Reconstruct3D entry\r\n", -1, false},
		{"coordinate warning only", "undefined", strings.Replace(current, "2012", "5001", 1), -1, false},
		{"no log", "undefined", "", -1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.Reconstruction3D.Status, m.QueuePosition = tc.status, tc.position
			path := filepath.Join(dir, "SDK_Log.txt")
			if tc.text == "" {
				if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte(tc.text), 0600); err != nil {
				t.Fatal(err)
			}
			if got := s.sfmRemovedAllImages(r.ID, m); got != tc.failed {
				t.Fatalf("terminal SfM failure = %v, want %v", got, tc.failed)
			}
		})
	}
	t.Run("retry reuses the running mission", func(t *testing.T) {
		for _, event := range []terralink.Event{
			{Run: r.ID, Node: "terraCreate", State: "succeeded"},
			{Run: r.ID, Node: "terraCreate", State: "running"},
			{Run: r.ID, Node: "terraSubmit", State: "skipped"},
		} {
			if _, err := s.link.Apply(event); err != nil {
				t.Fatal(err)
			}
		}
		m.QueuePosition, m.Reconstruction3D.Status = -1, "undefined"
		if err := os.WriteFile(filepath.Join(dir, "SDK_Log.txt"), []byte(sfmLogLine(r.CreatedAt)), 0600); err != nil {
			t.Fatal(err)
		}
		if !s.sfmRemovedAllImages(r.ID, m) {
			t.Fatal("lost the current mission's error after its receipt was reused")
		}
	})
}

// The receipt describes queue admission. A later lookup can see the mission leave
// the queue without ever starting its 3D stage, as happened on the workstation.
type sfmWorkstation struct {
	fakeTerra
	images, position int
	dir              string
	dropped          atomic.Bool
}

func (f *sfmWorkstation) Submit(_ context.Context, name, _ string) (*terra.Receipt, error) {
	m := terra.Mission{MissionID: 8168, UUID: "flight-8168", Name: name, MissionDir: f.dir, QueuePosition: f.position}
	m.Reconstruction3D.Status = "undefined"
	if err := os.WriteFile(filepath.Join(f.dir, "models", "pc", "0", "SDK_Log.txt"), []byte(sfmLogLine(time.Now())), 0600); err != nil {
		return nil, err
	}
	f.missions = append(f.missions, &m)
	return &terra.Receipt{Mission: m, State: "queued", Images: f.images}, nil
}

func (f *sfmWorkstation) Lookup(ctx context.Context, name string) (*terra.Status, error) {
	st, err := f.fakeTerra.Lookup(ctx, name)
	if f.dropped.Load() && len(st.Missions) == 1 {
		st.Missions[0].QueuePosition = -1
	}
	return st, err
}

func TestCodevTerraReceiptAndLateFailure(t *testing.T) {
	for _, tc := range []struct {
		name, client     string
		images, position int
		dropOnSubmit     bool
		wantHTTP         int
	}{
		{"early SfM failure", "codev", 5, 0, true, 502},
		{"already left by receipt", "codev", 5, -1, true, 502},
		{"observation expires", "codev", 5, 0, false, 200},
		{"queued behind another mission", "codev", 5, 1, true, 200},
		{"larger batch", "codev", 6, 0, true, 200},
		{"other client", "survey", 5, 0, true, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &sfmWorkstation{images: tc.images, position: tc.position, dir: t.TempDir()}
			if err := os.MkdirAll(filepath.Join(f.dir, "models", "pc", "0"), 0755); err != nil {
				t.Fatal(err)
			}
			f.dropped.Store(tc.dropOnSubmit)
			s, err := New(Options{Manager: mustManager(t), DataDir: t.TempDir(), Terra: f})
			if err != nil {
				t.Fatal(err)
			}
			s.watchInterval, s.receiptWindow = 5*time.Millisecond, 200*time.Millisecond
			if err := s.link.SetSettings(terralink.Settings{Enabled: true}); err != nil {
				t.Fatal(err)
			}
			h := httptest.NewServer(s.Handler())
			defer h.Close()
			base := h.URL + "/api/terra-link"
			// Deployed Codev declares its client on the claim, then submits only run/name/photos.
			if status, _ := postJSON(t, base+"/events", map[string]string{"run": "r", "taskId": "2835", "client": tc.client, "node": "claim", "state": "succeeded"}); status != 200 {
				t.Fatalf("claim returned %d", status)
			}
			status, receipt := postJSON(t, base+"/terra", map[string]string{"run": "r", "name": "flight", "photos": photoBatch(t, "image")})
			if status != tc.wantHTTP || (status == http.StatusOK && receipt["state"] != "queued") || (status == http.StatusBadGateway && !strings.Contains(receipt["error"].(string), "2012")) {
				t.Fatalf("receipt: %d %+v", status, receipt)
			}
			f.dropped.Store(true)
			deadline := time.Now().Add(3 * time.Second)
			for {
				r, _ := s.link.Find("r")
				if _, watching := s.watching.Load("r"); !watching && r.State == "failed" && len(r.Alerts) == 1 && strings.Contains(r.Nodes["reconstruct"].Message, "2012") {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("expected persisted failure and alert: %+v", r)
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}
