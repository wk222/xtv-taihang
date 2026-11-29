package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/li904338203/tabtv/backend/internal/provider/protocol"
)

const testKey = "muse-test-secret-key"

// fakeMuse 是照 muse2api 的真实接口（routes/videos.py、routes/media.py）写的假上游。
type fakeMuse struct {
	mu       sync.Mutex
	submits  []map[string]any
	status   string // queued / running / succeeded / failed
	errField any
	noResult bool
	srv      *httptest.Server
}

func newFakeMuse(t *testing.T) *fakeMuse {
	t.Helper()
	f := &fakeMuse{status: "queued"}
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+testKey {
				http.Error(w, `{"error":"bad key"}`, http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("POST /v1/videos", auth(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.submits = append(f.submits, body)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "task_1", "object": "video", "status": "queued"})
	}))
	mux.HandleFunc("GET /v1/videos/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		view := map[string]any{"id": r.PathValue("id"), "object": "video", "status": f.status, "progress": 40, "error": f.errField}
		if f.status == "succeeded" && !f.noResult {
			// muse2api 按请求的 Host 拼地址；这里故意给一个我们不该信的主机。
			view["result"] = map[string]any{"url": "http://example.invalid/v1/media/vid_abc.mp4", "mime": "video/mp4"}
		}
		_ = json.NewEncoder(w).Encode(view)
	}))
	mux.HandleFunc("GET /v1/media/{name}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("FAKE-MP4-BYTES"))
	})
	mux.HandleFunc("GET /img.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nxx"))
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMuse) setStatus(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = s
}

func (f *fakeMuse) submitCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.submits)
}

func (f *fakeMuse) lastSubmit() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.submits[len(f.submits)-1]
}

func newTestBridge(t *testing.T, f *fakeMuse) *httptest.Server {
	t.Helper()
	b := newBridge(f.srv.URL, testKey, 10)
	b.logf = func(string, ...any) {}
	srv := httptest.NewServer(b.routes())
	t.Cleanup(srv.Close)
	return srv
}

// buildSubmit 用 tabtv 真正的 openai_video 协议构造提交请求 —— 转接层要接得住的是它，不是我们想象的形状。
func buildSubmit(t *testing.T, job protocol.Job) protocol.Request {
	t.Helper()
	p, ok := protocol.Get("openai_video")
	if !ok {
		t.Fatal("没有注册 openai_video 协议")
	}
	req, err := p.BuildSubmit(job)
	if err != nil {
		t.Fatalf("协议构造提交失败：%v", err)
	}
	return req
}

func send(t *testing.T, method, url string, body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func textJob() protocol.Job {
	return protocol.Job{
		OperationCode: "text2video", UpstreamModel: "muse-video", Prompt: "黑狗站在院子里，镜头缓慢推近",
		Params: map[string]any{"duration": 10, "aspect_ratio": "9:16", "resolution": "720p"},
	}
}

func TestSubmitTranslatesSpec(t *testing.T) {
	f := newFakeMuse(t)
	srv := newTestBridge(t, f)
	job := textJob()
	job.UpstreamModel = "taihang-muse" // tabtv 里的型号名是我们自己起的，muse2api 只认 muse-video
	req := buildSubmit(t, job)

	status, body := send(t, req.Method, srv.URL+"/v1"+req.Path, req.Body)
	if status != http.StatusAccepted {
		t.Fatalf("提交应受理（202），得到 %d：%s", status, body)
	}
	got := f.lastSubmit()
	if got["model"] != "muse-video" || got["duration"] != float64(10) || got["size"] != "720x1280" {
		t.Fatalf("上游收到的规格不对：%v", got)
	}
	if _, has := got["image"]; has {
		t.Fatalf("文生视频不该带首帧：%v", got)
	}
	p, _ := protocol.Get("openai_video")
	res, err := p.ParseSubmit(status, body)
	if err != nil || res.TaskID != "task_1" || !res.Async {
		t.Fatalf("tabtv 协议解析提交响应失败：%+v %v", res, err)
	}
}

func TestSubmitImageBecomesDataURI(t *testing.T) {
	f := newFakeMuse(t)
	srv := newTestBridge(t, f)
	job := textJob()
	job.OperationCode = "img2video"
	job.Media = []protocol.Media{{Kind: "image", Value: f.srv.URL + "/img.png", MIME: "image/png"}}
	req := buildSubmit(t, job)

	if status, body := send(t, req.Method, srv.URL+"/v1"+req.Path, req.Body); status != http.StatusAccepted {
		t.Fatalf("得到 %d：%s", status, body)
	}
	img, _ := f.lastSubmit()["image"].(string)
	if !strings.HasPrefix(img, "data:image/png;base64,") {
		t.Fatalf("首帧应转成 data URI（muse2api 自己取图会拦本机地址），得到 %q", img)
	}
}

func TestRejectsWhatMuseCannotDo(t *testing.T) {
	f := newFakeMuse(t)
	srv := newTestBridge(t, f)
	cases := map[string]string{
		"超过时长上限":     `{"prompt":"p","seconds":15,"metadata":{}}`,
		"零秒":         `{"prompt":"p","seconds":0,"metadata":{}}`,
		"没有提示词":      `{"prompt":" ","seconds":5,"metadata":{}}`,
		"参考视频":       `{"prompt":"p","seconds":5,"metadata":{"video_urls":["http://x/v.mp4"]}}`,
		"参考音频":       `{"prompt":"p","seconds":5,"metadata":{"audio_urls":["http://x/a.mp3"]}}`,
		"首尾帧":        `{"prompt":"p","seconds":5,"metadata":{"mode":"frames","first_frame_url":"http://x/1.png","last_frame_url":"http://x/2.png"}}`,
		"两张参考图":      `{"prompt":"p","seconds":5,"metadata":{"image_urls":["http://x/1.png","http://x/2.png"]}}`,
		"请求体不是 JSON": `not json`,
	}
	for name, body := range cases {
		status, out := send(t, http.MethodPost, srv.URL+"/v1/videos", []byte(body))
		if status != http.StatusBadRequest {
			t.Errorf("%s：应 400，得到 %d：%s", name, status, out)
		}
	}
	if n := f.submitCount(); n != 0 {
		t.Fatalf("被拒的请求一次都不该到达 muse（到达了 %d 次）", n)
	}
	// 时长的拒绝要把原因说清楚，tabtv 会把这段原文放进失败信息。
	_, out := send(t, http.MethodPost, srv.URL+"/v1/videos", []byte(cases["超过时长上限"]))
	if !strings.Contains(string(out), "最长 10 秒") || !strings.Contains(string(out), "15 秒") {
		t.Fatalf("时长拒绝的原因没写清楚：%s", out)
	}
}

func TestQueryMapsStatusesForTabtv(t *testing.T) {
	f := newFakeMuse(t)
	srv := newTestBridge(t, f)
	p, _ := protocol.Get("openai_video")
	query := func() protocol.Result {
		t.Helper()
		req, ok := p.BuildQuery(protocol.Job{}, "task_1")
		if !ok {
			t.Fatal("协议不给查询请求")
		}
		status, body := send(t, http.MethodGet, srv.URL+"/v1"+strings.ReplaceAll(req.Path, "{taskId}", "task_1"), nil)
		res, err := p.ParseQuery(status, body)
		if err != nil {
			t.Fatalf("解析失败：%v（%d %s）", err, status, body)
		}
		return res
	}

	for _, s := range []string{"queued", "running"} {
		f.setStatus(s)
		if res := query(); res.State != protocol.StatePending {
			t.Errorf("%s 应是进行中，得到 %v", s, res.State)
		}
	}

	f.setStatus("succeeded")
	res := query()
	if res.State != protocol.StateSuccess || len(res.Outputs) != 1 || res.Outputs[0].Value != "/v1/videos/task_1/content" || res.Outputs[0].AuthRequired {
		t.Fatalf("完成态不对：%+v", res)
	}

	f.setStatus("failed")
	f.errField = map[string]any{"message": "视频服务那边出了问题"}
	if res := query(); res.State != protocol.StateFailed || !strings.Contains(res.Message, "视频服务那边出了问题") {
		t.Fatalf("失败态要带上游原话：%+v", res)
	}

	f.setStatus("cancelled")
	f.errField = nil
	if res := query(); res.State != protocol.StateFailed {
		t.Fatalf("cancelled 应算失败：%+v", res)
	}

	f.setStatus("succeeded")
	f.noResult = true
	if res := query(); res.State != protocol.StateFailed {
		t.Fatalf("完成但没有视频地址，不能当成功：%+v", res)
	}
}

func TestContentProxiesVideoFromConfiguredUpstream(t *testing.T) {
	f := newFakeMuse(t)
	srv := newTestBridge(t, f)

	f.setStatus("running")
	if status, _ := send(t, http.MethodGet, srv.URL+"/v1/videos/task_1/content", nil); status != http.StatusConflict {
		t.Fatalf("没完成就取视频应 409，得到 %d", status)
	}

	f.setStatus("succeeded")
	resp, err := http.Get(srv.URL + "/v1/videos/task_1/content")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(data) != "FAKE-MP4-BYTES" || resp.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("视频没有原样转出来：%d %q %q", resp.StatusCode, data, resp.Header.Get("Content-Type"))
	}
}

func TestTaskIDIsValidatedBeforeReachingUpstream(t *testing.T) {
	f := newFakeMuse(t)
	srv := newTestBridge(t, f)
	for _, id := range []string{"a.b", "a%20b", "..", strings.Repeat("x", 200)} {
		if status, _ := send(t, http.MethodGet, srv.URL+"/v1/videos/"+id, nil); status != http.StatusBadRequest && status != http.StatusNotFound && status != http.StatusMovedPermanently {
			t.Errorf("任务号 %q 应被拦下，得到 %d", id, status)
		}
	}
}

func TestUpstreamErrorsSurfaceWithoutLeakingKey(t *testing.T) {
	f := newFakeMuse(t)
	b := newBridge(f.srv.URL, "wrong-key", 10)
	b.logf = func(string, ...any) {}
	srv := httptest.NewServer(b.routes())
	t.Cleanup(srv.Close)

	status, out := send(t, http.MethodPost, srv.URL+"/v1/videos", []byte(`{"prompt":"p","seconds":5,"metadata":{}}`))
	if status != http.StatusUnauthorized || !strings.Contains(string(out), "muse2api 拒绝了提交") {
		t.Fatalf("上游 401 应带原因透出：%d %s", status, out)
	}
	if strings.Contains(string(out), "wrong-key") || strings.Contains(string(out), testKey) {
		t.Fatalf("响应里不该出现密钥：%s", out)
	}
}

func TestUpstreamDownIsBadGateway(t *testing.T) {
	f := newFakeMuse(t)
	b := newBridge(f.srv.URL, testKey, 10)
	f.srv.Close()
	srv := httptest.NewServer(b.routes())
	t.Cleanup(srv.Close)
	if status, out := send(t, http.MethodPost, srv.URL+"/v1/videos", []byte(`{"prompt":"p","seconds":5,"metadata":{}}`)); status != http.StatusBadGateway || !strings.Contains(string(out), "连不上 muse2api") {
		t.Fatalf("上游没起来应 502 并说清楚：%d %s", status, out)
	}
}

func TestModelsListsMuseVideo(t *testing.T) {
	srv := newTestBridge(t, newFakeMuse(t))
	status, out := send(t, http.MethodGet, srv.URL+"/v1/models", nil)
	if status != http.StatusOK || !strings.Contains(string(out), `"muse-video"`) {
		t.Fatalf("%d %s", status, out)
	}
}

func TestRequireLoopback(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:18611", "localhost:18611", "[::1]:18611"} {
		if err := requireLoopback(ok); err != nil {
			t.Errorf("%s 应放行：%v", ok, err)
		}
	}
	for _, bad := range []string{"0.0.0.0:18611", ":18611", "192.168.1.5:18611", "example.com:80", "noport"} {
		if err := requireLoopback(bad); err == nil {
			t.Errorf("%s 应拒绝", bad)
		}
	}
}

func TestLoadKey(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "api_key")
	if err := os.WriteFile(file, []byte("  file-secret \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUSE2API_KEY", "")
	if k, err := loadKey(file); err != nil || k != "file-secret" {
		t.Fatalf("从文件读：%q %v", k, err)
	}
	t.Setenv("MUSE2API_KEY", "env-secret")
	if k, err := loadKey(file); err != nil || k != "env-secret" {
		t.Fatalf("环境变量应优先：%q %v", k, err)
	}
	t.Setenv("MUSE2API_KEY", "")
	if _, err := loadKey(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("没有密钥应报错")
	}
	empty := filepath.Join(dir, "empty")
	_ = os.WriteFile(empty, []byte("\n"), 0o600)
	if _, err := loadKey(empty); err == nil {
		t.Fatal("空密钥文件应报错")
	}
}
