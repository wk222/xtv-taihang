package domain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRecordJSON_ID按契约输出字符串(t *testing.T) {
	uid := int64(99)
	rec := Record{
		ID: 1, WorkspaceID: 2, GenerationID: 77, MediaID: 1001,
		DecidedBy: &uid, CreatedAt: time.Unix(0, 0).UTC(), UpdatedAt: time.Unix(0, 0).UTC(),
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "generationId", "mediaId", "decidedBy"} {
		if _, ok := wire[key].(string); !ok {
			t.Fatalf("%s 应按契约输出字符串，实际 %T（%v）", key, wire[key], wire[key])
		}
	}
	if _, exposed := wire["workspaceId"]; exposed {
		t.Fatal("workspaceId 是内部归属字段，不应暴露给接口响应")
	}
}

func TestCheckMachine(t *testing.T) {
	ok, issues := CheckMachine(ProbeResult{
		DurationMS: 5100, Width: 720, Height: 1280, FrameStdDev: 28.4, SampleFrames: 6,
	}, MachineCheckSpec{ExpectedDurationSec: 5, ExpectedAspectRatio: "9:16"})
	if !ok || len(issues) != 0 {
		t.Fatalf("正常视频应通过机检，得到 %+v", issues)
	}

	ok, issues = CheckMachine(ProbeResult{
		DurationMS: 12000, Width: 1280, Height: 720, FrameStdDev: 1.0, SampleFrames: 6, BlackFrames: 6,
	}, MachineCheckSpec{ExpectedDurationSec: 5, ExpectedAspectRatio: "9:16"})
	if ok || len(issues) < 3 {
		t.Fatalf("异常视频应检出时长、画幅、黑屏问题，实际 %+v", issues)
	}
}

func TestParseVisionReply(t *testing.T) {
	raw := "```json\n{\"score\": 8, \"verdict\": \"pass\", \"summary\": \"画面稳定无字幕\", \"issues\": []}\n```"
	res := ParseVisionReply(raw)
	if res.Score != 8 || res.Verdict != VisionPass || len(res.Issues) != 0 {
		t.Fatalf("解析失败：%+v", res)
	}

	bad := ParseVisionReply("我觉得还行吧")
	if bad.Verdict != VisionWarn || bad.Score != 5 {
		t.Fatalf("非 JSON 应容错回 warn：%+v", bad)
	}
}

func TestSelectBestCandidate(t *testing.T) {
	recs := []Record{
		{OutputIndex: 0, MachineOK: false, VisionScore: 9},
		{OutputIndex: 1, MachineOK: true, VisionScore: 6},
		{OutputIndex: 2, MachineOK: true, VisionScore: 9},
	}
	SelectBestCandidate(recs)
	if !recs[2].Recommended || recs[0].Recommended || recs[1].Recommended {
		t.Fatalf("应推荐候选 2（machineOK 且最高分）：%+v", recs)
	}

	hint := BuildRetryPromptHint(Record{
		MachineIssues: []MachineIssue{{Code: "duration_mismatch", Message: "时长不符"}},
		VisionIssues:  []string{"出现字幕"},
	}, "狗在飘")
	if !strings.Contains(hint, "狗在飘") || !strings.Contains(hint, "出现字幕") {
		t.Fatalf("退回建议拼装异常：%q", hint)
	}
}
