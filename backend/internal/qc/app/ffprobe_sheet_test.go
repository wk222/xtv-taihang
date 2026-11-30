package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/li904338203/xtv/backend/internal/platform/ffbin"
	"github.com/li904338203/xtv/backend/internal/qc/domain"
)

// 真实 ffmpeg 抽帧与机检（没有 ffmpeg 的机器跳过）。
// ffprobe_sheet 是质检的物理地基：联系表出不来、尺寸读错、黑帧数错，后面整条链都是空谈。

func genVideo(t *testing.T, lavfi, name string) string {
	t.Helper()
	if _, err := exec.LookPath(ffbin.FFmpeg()); err != nil {
		t.Skip("本机没有 ffmpeg")
	}
	out := filepath.Join(t.TempDir(), name)
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-f", "lavfi", "-i", lavfi, "-pix_fmt", "yuv420p", out}
	if blob, err := exec.Command(ffbin.FFmpeg(), args...).CombinedOutput(); err != nil {
		t.Fatalf("生成测试视频失败：%v\n%s", err, blob)
	}
	return out
}

func TestFFVideoInspector_真实抽帧与物理特征(t *testing.T) {
	// testsrc 是彩色动态图：2 秒 25fps，320×240。
	video := genVideo(t, "testsrc=size=320x240:rate=25:duration=2", "src.mp4")
	probe, sheet, err := FFVideoInspector{}.InspectFile(context.Background(), video)
	if err != nil {
		t.Fatal(err)
	}
	if probe.Width != 320 || probe.Height != 240 {
		t.Errorf("尺寸应读出 320×240，实际 %d×%d", probe.Width, probe.Height)
	}
	if probe.DurationMS < 1500 || probe.DurationMS > 2600 {
		t.Errorf("时长应约 2000ms，实际 %d", probe.DurationMS)
	}
	// 联系表必须是 JPEG 原始字节（不再是 data URI：入库的是媒体对象，data URI 只在调视觉模型时临时拼）。
	if len(sheet) < 4 || sheet[0] != 0xFF || sheet[1] != 0xD8 {
		t.Fatalf("联系表应是 JPEG 字节，实际头部 % x", sheet[:4])
	}
	if probe.SampleFrames == 0 {
		t.Error("彩色动态图应有有效采样格")
	}
	if probe.FrameStdDev < 5 {
		t.Errorf("testsrc 画面丰富，亮度标准差不应过低：%v", probe.FrameStdDev)
	}
	if probe.BlackFrames != 0 {
		t.Errorf("testsrc 不应有黑格，实际 %d", probe.BlackFrames)
	}

	// 物理机检对这条正常视频不该报黑屏/死画面。
	spec := domain.MachineCheckSpec{ExpectedDurationSec: 2, ExpectedAspectRatio: "4:3"}
	ok, issues := domain.CheckMachine(probe, spec)
	for _, i := range issues {
		if i.Code == "blank_or_frozen" {
			t.Errorf("正常视频不该报 %s：%s", i.Code, i.Message)
		}
	}
	_ = ok
}

func TestFFVideoInspector_纯黑视频被机检抓住(t *testing.T) {
	video := genVideo(t, "color=black:size=320x240:rate=25:duration=2", "black.mp4")
	probe, sheet, err := FFVideoInspector{}.InspectFile(context.Background(), video)
	if err != nil {
		t.Fatal(err)
	}
	if len(sheet) == 0 {
		t.Fatal("黑视频也应出联系表（人要看的就是这张全黑的图）")
	}
	if probe.BlackFrames == 0 {
		t.Errorf("纯黑视频应检出黑格，实际 BlackFrames=%d StdDev=%v", probe.BlackFrames, probe.FrameStdDev)
	}
	spec := domain.MachineCheckSpec{ExpectedDurationSec: 2}
	ok, issues := domain.CheckMachine(probe, spec)
	if ok {
		t.Errorf("纯黑视频机检不该通过：%+v", issues)
	}
}

func TestFFVideoInspector_坏文件报错而不是panic(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.mp4")
	if err := os.WriteFile(bad, []byte("not a video at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath(ffbin.FFmpeg()); err != nil {
		t.Skip("本机没有 ffmpeg")
	}
	_, _, err := FFVideoInspector{}.InspectFile(context.Background(), bad)
	if err == nil {
		t.Fatal("坏文件应报错")
	}
}
