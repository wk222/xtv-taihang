package protocol

import (
	"reflect"
	"testing"
)

func TestMuseVideo_单条最长10秒(t *testing.T) {
	lim, ok := VideoLimitsOf("muse_video", "text2video")
	if !ok || lim.MaxSeconds != 10 || lim.MinSeconds != openAIVideoMinSeconds {
		t.Fatalf("muse_video 时长范围不对：%+v ok=%v", lim, ok)
	}
	if err := lim.CheckDuration(30); err == nil {
		t.Fatal("30 秒应该报越界（智能体靠它判断一次放不下）")
	}
	if err := lim.CheckDuration(10); err != nil {
		t.Fatalf("10 秒应放行：%v", err)
	}
	// openai_video 本身不受影响。
	if oa, _ := VideoLimitsOf("openai_video", "text2video"); oa.MaxSeconds != openAIVideoMaxSeconds {
		t.Fatalf("openai_video 的上限被改了：%+v", oa)
	}
	if _, ok := VideoLimitsOf("muse_video", "no_such_operation"); ok {
		t.Fatal("不支持的操作不该声明范围")
	}
}

func TestMuseVideo_请求与openai_video一致(t *testing.T) {
	job := videoJob("text2video", map[string]any{"resolution": "720p", "aspect_ratio": "9:16", "duration": "10"})
	a, err := openAIVideo{}.BuildSubmit(job)
	if err != nil {
		t.Fatal(err)
	}
	b, err := museVideo{}.BuildSubmit(job)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("请求体应与 openai_video 一致：\n%+v\n%+v", a, b)
	}
	m := museVideo{}
	if m.Code() != "muse_video" || !m.Async() || !m.RequiresQueryPath() {
		t.Fatal("协议码或异步属性不对")
	}
}
