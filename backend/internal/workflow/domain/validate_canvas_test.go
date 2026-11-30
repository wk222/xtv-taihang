package domain

import (
	"encoding/json"
	"testing"
)

func TestValidateCanvasWorkflow_标准多镜头工作流通过(t *testing.T) {
	raw := json.RawMessage(`{
		"nodes": [
			{"id":"img1","type":"image","title":"首帧1","params":{}},
			{"id":"c1","type":"text","title":"镜头1评审","params":{"model":"taihang_council","prompt":"无字幕。黑狗站在地上。无字幕。"}},
			{"id":"v1","type":"video","title":"镜头1","params":{"model":"muse","mode":"first_frame","duration":10,"prompt":"无字幕。黑狗站在地上。无字幕。"}},
			{"id":"c2","type":"text","title":"镜头2评审","params":{"model":"taihang_council","prompt":"无字幕。白狗站在院子里。无字幕。"}},
			{"id":"v2","type":"video","title":"镜头2","params":{"model":"muse","duration":5,"prompt":"无字幕。白狗站在院子里。无字幕。"}},
			{"id":"sc1","type":"smartcut","title":"成片时间线","params":{}}
		],
		"edges": [
			{"id":"e1","source":"c1","target":"v1","order":1},
			{"id":"e2","source":"img1","target":"v1","order":2},
			{"id":"e3","source":"c2","target":"v2","order":1},
			{"id":"e4","source":"v1","target":"sc1","order":1},
			{"id":"e5","source":"v2","target":"sc1","order":2}
		]
	}`)

	rep := ValidateCanvasWorkflow(raw)
	if !rep.OK || len(rep.Errors) != 0 {
		t.Fatalf("标准多镜头工作流应校验通过，得到错误：%+v", rep.Errors)
	}
	if rep.VideoCount != 2 {
		t.Fatalf("期望 2 个视频节点，得到 %d", rep.VideoCount)
	}
}

func TestValidateCanvasWorkflow_拦住缺评审缺首帧超时长与未入时间线(t *testing.T) {
	raw := json.RawMessage(`{
		"nodes": [
			{"id":"v1","type":"video","title":"裸视频1","params":{"model":"muse_video","mode":"first_frame","duration":15}},
			{"id":"v2","type":"video","title":"裸视频2","params":{"model":"muse","duration":5,"durationSec":10,"prompt":"测试"}}
		],
		"edges": []
	}`)

	rep := ValidateCanvasWorkflow(raw)
	if rep.OK {
		t.Fatal("存在严重缺口时校验不应通过")
	}

	codes := map[string]bool{}
	for _, e := range rep.Errors {
		codes[e.Code] = true
	}
	for _, want := range []string{
		"missing_prompt",
		"missing_council",
		"missing_first_frame",
		"duration_exceeds_model_limit",
		"duration_mismatch",
		"missing_timeline_edge",
	} {
		if !codes[want] {
			t.Errorf("期望检出 %s，实际错误集合：%v", want, rep.Errors)
		}
	}
}
