package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// bridge 把 muse2api（本机的免费视频通道，OpenAI 形状但词表不同）转成 tabtv 的 openai_video 协议。
//
// 为什么要一层转接而不是给 tabtv 加一个协议：
//   - tabtv 的 openai_video 发的是「OpenAI 信封 + metadata 里放规格与参考」，期望状态词是
//     queued / in_progress / completed / failed，产物在 result_url；
//   - muse2api 读的是 prompt / duration|seconds / size / image，状态词是 queued / running /
//     succeeded / failed / cancelled，产物在 result.url，而且忽略 metadata；
//   - 加协议要改上游的协议名单（catalog/domain/protocol.go，占最后一个补丁名额）；转接层是独立进程，
//     不动上游文件，muse2api 本来也只经 HTTP 调用。
//
// 它只做「翻译」，不做「决定」：muse 做不到的事（超过上限的时长、参考视频/音频、首尾帧、多张图）一律
// 明确拒绝，而不是悄悄降级 —— 悄悄把 15 秒缩成 10 秒，账本上记的却是 15 秒，对账时才发现。
type bridge struct {
	upstream string // muse2api 根地址，无尾斜杠
	key      string // muse2api 的密钥（只放内存，不进日志）
	maxSecs  int    // muse 单条实际上限（2026-11-29 实测 10 秒）
	http     *http.Client
	logf     func(format string, args ...any)
}

func newBridge(upstream, key string, maxSecs int) *bridge {
	return &bridge{
		upstream: strings.TrimRight(upstream, "/"),
		key:      key,
		maxSecs:  maxSecs,
		http:     &http.Client{Timeout: 120 * time.Second},
		logf:     log.Printf,
	}
}

func (b *bridge) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/videos", b.submit)
	mux.HandleFunc("GET /v1/videos/{id}", b.query)
	mux.HandleFunc("GET /v1/videos/{id}/content", b.content)
	mux.HandleFunc("GET /v1/models", b.models)
	return mux
}

var taskIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,96}$`)

const maxImageBytes = 12 << 20

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, format string, args ...any) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"message": fmt.Sprintf(format, args...)}})
}

// museSize 把画幅换成发给 muse 的像素尺寸。
//
// 实测（2026-11-29，同提示词同首帧）：size="9:16" 在 10 秒时得到 896x1024、15 秒时得到 720x1280，
// 画幅词不可靠；size="720x1280" 稳定得到 720x1280。只有 9:16 测过，其它值原样透传。
func museSize(ratio string) string {
	if ratio == "9:16" {
		return "720x1280"
	}
	return ratio
}

// mapStatus 把 muse2api 的状态词翻成 openai_video 协议认的四个词。未知词按进行中算（多轮询几次，由死线兜底）。
func mapStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "succeeded", "completed":
		return "completed"
	case "failed", "error", "cancelled", "interrupted":
		return "failed"
	case "queued", "pending":
		return "queued"
	}
	return "in_progress"
}

type submitIn struct {
	Model    string `json:"model"`
	Prompt   string `json:"prompt"`
	Seconds  int    `json:"seconds"`
	Metadata struct {
		Resolution    string   `json:"resolution"`
		Ratio         string   `json:"ratio"`
		Mode          string   `json:"mode"`
		ImageURLs     []string `json:"image_urls"`
		VideoURLs     []string `json:"video_urls"`
		AudioURLs     []string `json:"audio_urls"`
		FirstFrameURL string   `json:"first_frame_url"`
		LastFrameURL  string   `json:"last_frame_url"`
	} `json:"metadata"`
}

// check 拒绝 muse 做不到的请求，返回给人看的原因。
func (in submitIn) check(maxSecs int) string {
	m := in.Metadata
	switch {
	case strings.TrimSpace(in.Prompt) == "":
		return "muse 通道需要提示词"
	case in.Seconds < 1 || in.Seconds > maxSecs:
		return fmt.Sprintf("muse 免费通道单条最长 %d 秒，收到 %d 秒；请把时长改到 %d 秒以内，或换别的通道", maxSecs, in.Seconds, maxSecs)
	case len(m.VideoURLs) > 0 || len(m.AudioURLs) > 0:
		return "muse 通道不支持参考视频或参考音频"
	case m.FirstFrameURL != "" || m.LastFrameURL != "" || m.Mode == "frames":
		return "muse 通道不支持首尾帧，只支持文生视频或一张首帧图"
	case len(m.ImageURLs) > 1:
		return fmt.Sprintf("muse 通道只吃一张首帧图，收到 %d 张", len(m.ImageURLs))
	}
	return ""
}

// imageData 把参考图取成 data URI。自己取而不是把地址转给 muse2api：它自己取图会拦内网地址，
// 而 tabtv 给的图常常就在本机。
func (b *bridge) imageData(ctx context.Context, ref string) (string, error) {
	if strings.HasPrefix(ref, "data:") {
		return ref, nil
	}
	u, err := url.Parse(ref)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("参考图地址不是 http(s) 也不是 data URI")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ref, nil)
	if err != nil {
		return "", err
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", fmt.Errorf("取参考图失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("取参考图失败：HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return "", fmt.Errorf("取参考图失败：%w", err)
	}
	if len(data) > maxImageBytes {
		return "", fmt.Errorf("参考图超过 %d MB", maxImageBytes>>20)
	}
	mt := strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0])
	if !strings.HasPrefix(mt, "image/") {
		mt = http.DetectContentType(data)
	}
	return "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// call 调 muse2api，返回状态码与（限长的）响应体。
func (b *bridge) call(ctx context.Context, method, path string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.upstream+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+b.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, data, err
}

func snippet(data []byte) string {
	s := strings.TrimSpace(string(data))
	if r := []rune(s); len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return s
}

func (b *bridge) submit(w http.ResponseWriter, r *http.Request) {
	var in submitIn
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法的 JSON：%v", err)
		return
	}
	if msg := in.check(b.maxSecs); msg != "" {
		writeError(w, http.StatusBadRequest, "%s", msg)
		return
	}
	// 模型名固定：tabtv 里的型号码是我们自己起的名字，muse2api 只认 muse-video。
	body := map[string]any{"model": "muse-video", "prompt": in.Prompt, "duration": in.Seconds}
	if size := museSize(in.Metadata.Ratio); size != "" {
		body["size"] = size
	}
	if len(in.Metadata.ImageURLs) == 1 {
		img, err := b.imageData(r.Context(), in.Metadata.ImageURLs[0])
		if err != nil {
			writeError(w, http.StatusBadRequest, "%v", err)
			return
		}
		body["image"] = img
	}
	status, data, err := b.call(r.Context(), http.MethodPost, "/v1/videos", body)
	if err != nil {
		writeError(w, http.StatusBadGateway, "连不上 muse2api：%v", err)
		return
	}
	if status >= 300 {
		writeError(w, status, "muse2api 拒绝了提交：%s", snippet(data))
		return
	}
	var out struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(data, &out); err != nil || out.ID == "" {
		writeError(w, http.StatusBadGateway, "muse2api 没有返回任务号：%s", snippet(data))
		return
	}
	b.logf("提交 task=%s 秒数=%d 尺寸=%v 首帧=%t", out.ID, in.Seconds, body["size"], body["image"] != nil)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"id": out.ID, "object": "video", "status": mapStatus(out.Status), "model": in.Model,
	})
}

type upstreamTask struct {
	ID       string          `json:"id"`
	Status   string          `json:"status"`
	Progress any             `json:"progress"`
	Error    any             `json:"error"`
	Result   *upstreamResult `json:"result"`
}

type upstreamResult struct {
	URL string `json:"url"`
}

func (b *bridge) fetchTask(w http.ResponseWriter, r *http.Request) (upstreamTask, bool) {
	id := r.PathValue("id")
	if !taskIDPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, "任务号格式不对")
		return upstreamTask{}, false
	}
	status, data, err := b.call(r.Context(), http.MethodGet, "/v1/videos/"+id, nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, "连不上 muse2api：%v", err)
		return upstreamTask{}, false
	}
	if status >= 300 {
		writeError(w, status, "muse2api 查询失败：%s", snippet(data))
		return upstreamTask{}, false
	}
	var t upstreamTask
	if err := json.Unmarshal(data, &t); err != nil {
		writeError(w, http.StatusBadGateway, "muse2api 返回的不是 JSON：%s", snippet(data))
		return upstreamTask{}, false
	}
	return t, true
}

func (b *bridge) query(w http.ResponseWriter, r *http.Request) {
	t, ok := b.fetchTask(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	st := mapStatus(t.Status)
	out := map[string]any{"id": id, "object": "video", "status": st, "progress": t.Progress, "model": "muse-video"}
	switch st {
	case "completed":
		if t.Result == nil || t.Result.URL == "" {
			// 不替上游编地址：让 tabtv 把它当失败，原文落进错误信息。
			out["status"] = "failed"
			out["error"] = map[string]any{"message": "muse2api 说完成了但没有给视频地址"}
			break
		}
		// 相对路径：tabtv 的下载层按 Provider 地址补全，补全后同源。
		out["result_url"] = "/v1/videos/" + id + "/content"
		out["requires_auth"] = false
	case "failed":
		msg := errText(t.Error)
		if msg == "" {
			msg = "muse2api 报告任务失败（状态 " + t.Status + "）"
		}
		out["error"] = map[string]any{"message": msg}
	}
	writeJSON(w, http.StatusOK, out)
}

// errText 取 muse2api 的 error 字段里给人看的话：可能是字符串，也可能是带 message 的对象，也可能没有。
func errText(v any) string {
	switch e := v.(type) {
	case nil:
		return ""
	case string:
		return e
	case map[string]any:
		if m, ok := e["message"].(string); ok && m != "" {
			return m
		}
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}

func (b *bridge) content(w http.ResponseWriter, r *http.Request) {
	t, ok := b.fetchTask(w, r)
	if !ok {
		return
	}
	if mapStatus(t.Status) != "completed" || t.Result == nil || t.Result.URL == "" {
		writeError(w, http.StatusConflict, "任务还没有完成，没有视频可取（状态 %s）", t.Status)
		return
	}
	// 只取地址里的路径，主机换成我们自己配的 muse2api：它按请求的 Host 拼地址，不能信。
	mu, err := url.Parse(t.Result.URL)
	if err != nil || !strings.HasPrefix(mu.Path, "/v1/media/") {
		writeError(w, http.StatusBadGateway, "muse2api 给的视频地址不认识")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, b.upstream+mu.Path, nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, "%v", err)
		return
	}
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, "取视频失败：%v", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		writeError(w, http.StatusBadGateway, "取视频失败：HTTP %d", resp.StatusCode)
		return
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "video/mp4"
	}
	w.Header().Set("Content-Type", ct)
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		w.Header().Set("Content-Length", cl)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, resp.Body)
}

func (b *bridge) models(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   []map[string]any{{"id": "muse-video", "object": "model", "owned_by": "muse2api"}},
	})
}
