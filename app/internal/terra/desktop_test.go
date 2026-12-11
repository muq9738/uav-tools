package terra

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBridgeFailureKeepsStageMissionAndRecovery(t *testing.T) {
	var f bridgeFailure
	data := `{"ok":false,"stage":"import","error":"照片导入超时","popups":["提示"],"home":false,"missionId":7,"uuid":"u","name":"survey_2","missionDir":"D:\\m"}`
	if err := json.Unmarshal([]byte(data), &f); err != nil {
		t.Fatal(err)
	}
	e := f.err()
	if e.Stage != "import" || e.Mission == nil || e.Mission.MissionID != 7 || e.Mission.UUID != "u" {
		t.Fatalf("error = %+v", e)
	}
	for _, part := range []string{"照片导入超时", "提示", "missionId 7", "未能自动返回首页"} {
		if !strings.Contains(e.Message, part) {
			t.Fatalf("message %q lacks %q", e.Message, part)
		}
	}
	if (bridgeFailure{Stage: "bridge", Error: "x"}).err().Mission != nil {
		t.Fatal("a failure before mission creation must not carry a mission")
	}
}
