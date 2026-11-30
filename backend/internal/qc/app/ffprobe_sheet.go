package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/li904338203/xtv/backend/internal/platform/ffbin"
	"github.com/li904338203/xtv/backend/internal/qc/domain"
)

const (
	qcFFTimeout = 25 * time.Second
	sheetCols   = 3
	sheetRows   = 2
)

// VideoInspector 抽取视频物理特征并生成 3×2 联系表（使用 ffbin，无 Python 依赖）。
// 返回的联系表是 JPEG 原始字节：入库的是媒体对象 ID，data URI 只在调视觉模型时临时拼。
type VideoInspector interface {
	InspectFile(ctx context.Context, videoPath string) (domain.ProbeResult, []byte, error)
}

// FFVideoInspector 使用随包 ffprobe / ffmpeg 实现 VideoInspector。
type FFVideoInspector struct{}

func (FFVideoInspector) InspectFile(ctx context.Context, videoPath string) (domain.ProbeResult, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, qcFFTimeout)
	defer cancel()

	probe, err := probeVideoMeta(ctx, videoPath)
	if err != nil {
		return probe, nil, err
	}

	dir := filepath.Dir(videoPath)
	sheetPath := filepath.Join(dir, "qc_sheet.jpg")

	// 计算 fps 使总抽帧数约等于 6 张（最低 0.5 fps，确保短片也能出 6 格或尽量填满 3×2）。
	fpsExpr := "1"
	if probe.DurationMS > 0 {
		sec := float64(probe.DurationMS) / 1000.0
		if sec > 0.5 {
			rate := float64(sheetCols*sheetRows) / sec
			if rate < 0.1 {
				rate = 0.1
			}
			fpsExpr = fmt.Sprintf("%.4f", rate)
		}
	}

	vf := fmt.Sprintf("fps=%s,scale=320:-2,tile=%dx%d", fpsExpr, sheetCols, sheetRows)
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, ffbin.FFmpeg(),
		"-y", "-v", "error", "-i", videoPath,
		"-vf", vf,
		"-frames:v", "1", "-q:v", "5",
		"--", sheetPath,
	)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// 退化兜底：部分极短视频可能不够拼 3×2，仅取第一帧缩放。
		fb := exec.CommandContext(ctx, ffbin.FFmpeg(),
			"-y", "-v", "error", "-i", videoPath,
			"-vf", "scale=480:-2", "-frames:v", "1", "-q:v", "5", "--", sheetPath,
		)
		if err2 := fb.Run(); err2 != nil {
			msg := strings.TrimSpace(stderr.String())
			if len(msg) > 200 {
				msg = msg[len(msg)-200:]
			}
			return probe, nil, fmt.Errorf("生成抽帧联系表失败：%w %s", err, msg)
		}
	}

	raw, err := readSheetBytes(sheetPath)
	if err != nil {
		return probe, nil, err
	}
	img, err := jpeg.Decode(bytes.NewReader(raw))
	if err == nil {
		probe.FrameStdDev, probe.BlackFrames, probe.SampleFrames = analyzeSheetLuma(img)
	}
	return probe, raw, nil
}

func probeVideoMeta(ctx context.Context, path string) (domain.ProbeResult, error) {
	var out domain.ProbeResult
	raw, err := exec.CommandContext(ctx, ffbin.FFprobe(),
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height:format=duration",
		"-of", "json",
		"--", path,
	).Output()
	if err != nil {
		return out, fmt.Errorf("ffprobe 读取视频元数据失败：%w", err)
	}
	var parsed struct {
		Streams []struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return out, fmt.Errorf("解析 ffprobe 输出失败：%w", err)
	}
	if len(parsed.Streams) > 0 {
		out.Width = parsed.Streams[0].Width
		out.Height = parsed.Streams[0].Height
	}
	if sec, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64); err == nil && sec > 0 {
		out.DurationMS = int(sec * 1000)
	}
	return out, nil
}

func readSheetBytes(path string) ([]byte, error) {
	b, err := readFileLimited(path, 8<<20)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, errors.New("抽帧联系表为空")
	}
	return b, nil
}

// analyzeSheetLuma 按 3×2 格子粗采样计算亮度标准差与黑屏格数。
func analyzeSheetLuma(img image.Image) (stdDev float64, blackTiles, totalTiles int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 12 || h < 8 {
		return 0, 0, 0
	}
	var sum, sumSq float64
	var samples int
	for r := 0; r < sheetRows; r++ {
		y0 := b.Min.Y + r*h/sheetRows
		y1 := b.Min.Y + (r+1)*h/sheetRows
		for c := 0; c < sheetCols; c++ {
			x0 := b.Min.X + c*w/sheetCols
			x1 := b.Min.X + (c+1)*w/sheetCols
			totalTiles++
			var tileSum, tileSq float64
			var tileN int
			stepX := max(1, (x1-x0)/16)
			stepY := max(1, (y1-y0)/12)
			for y := y0; y < y1; y += stepY {
				for x := x0; x < x1; x += stepX {
					cr, cg, cb, _ := img.At(x, y).RGBA()
					luma := (0.299*float64(cr) + 0.587*float64(cg) + 0.114*float64(cb)) / 256.0
					tileSum += luma
					tileSq += luma * luma
					tileN++
					sum += luma
					sumSq += luma * luma
					samples++
				}
			}
			if tileN > 0 {
				mean := tileSum / float64(tileN)
				v := math.Max(0, tileSq/float64(tileN)-mean*mean)
				if mean < 8.0 && math.Sqrt(v) < 3.0 {
					blackTiles++
				}
			}
		}
	}
	if samples == 0 {
		return 0, blackTiles, totalTiles
	}
	mean := sum / float64(samples)
	variance := math.Max(0, sumSq/float64(samples)-mean*mean)
	return math.Sqrt(variance), blackTiles, totalTiles
}
