package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/li904338203/tabtv/backend/internal/platform/resources"
)

// 付费闸门端到端（太行二开 M1 验收，设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §5、§9）。
//
// 真实启动整个运行时（内嵌 PG、事件总线、内存队列、执行器），上游换成本文件里的假 OpenAI Video 服务，
// 它数「被提交了几次」—— "只付一次"最硬的口径是上游的提交次数，而不是库里有几行。
//
// 覆盖：受理 → 停在等待批准（上游一次没碰）→ 同内容再来被拦 → 重启后还在 → 批准 → 上游恰好提交 1 次 → 成功 →
// 同内容已成功后可再抽卡（要重新批准）→ 驳回 → 上游提交次数不变。

// gateFakeUpstream 是最小的 OpenAI Video 兼容上游：提交、查询（先排队后完成）、下载成片。
type gateFakeUpstream struct {
	*httptest.Server
	submits atomic.Int32
	seq     atomic.Int32
	polls   sync.Map // 任务号 → 被查询次数
	mp4     []byte
}

func newGateFakeUpstream(t *testing.T) *gateFakeUpstream {
	t.Helper()
	mp4, err := os.ReadFile("testdata/one_second.mp4")
	if err != nil {
		t.Fatalf("读成片夹具：%v", err)
	}
	f := &gateFakeUpstream{mp4: mp4}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/videos", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		f.submits.Add(1)
		id := fmt.Sprintf("e2e-%d", f.seq.Add(1))
		f.polls.Store(id, new(atomic.Int32))
		gateWriteJSON(w, map[string]any{"id": id, "object": "video", "status": "queued"})
	})
	mux.HandleFunc("/v1/videos/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/v1/videos/")
		if id, ok := strings.CutSuffix(rest, "/content"); ok {
			if _, known := f.polls.Load(id); !known {
				http.Error(w, "任务不存在", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(f.mp4)
			return
		}
		v, ok := f.polls.Load(rest)
		if !ok {
			http.Error(w, "任务不存在", http.StatusNotFound)
			return
		}
		if n := v.(*atomic.Int32).Add(1); n < 2 {
			gateWriteJSON(w, map[string]any{"id": rest, "status": "queued"})
			return
		}
		gateWriteJSON(w, map[string]any{"id": rest, "status": "completed", "progress": 100,
			"result_url": "/v1/videos/" + rest + "/content", "requires_auth": true})
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func gateWriteJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

type gateCaller func(method, path string, body any, header ...string) (int, map[string]any)

// gateBootAt 在固定的数据目录里启动运行时（重启用例要两次指向同一个目录）。
func gateBootAt(t *testing.T, dir string) (*Runtime, gateCaller) {
	t.Helper()
	t.Setenv("TABTV_DATA_DIR", dir)
	rt, err := Boot(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("启动失败：%v", err)
	}
	call := func(method, path string, body any, header ...string) (int, map[string]any) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, path, rd)
		req.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		rec := httptest.NewRecorder()
		rt.Handler.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	return rt, call
}

// gateStr 取一个字段当字符串读（接口里的 ID 都是字符串形式；缺字段返回空串）。
func gateStr(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		return fmt.Sprint(v)
	}
}

// gateNum 取一个数字字段（JSON 数字解码成 float64）；缺字段或不是数字返回 0。
func gateNum(m map[string]any, k string) int64 {
	f, _ := m[k].(float64)
	return int64(f)
}

// checkGateSpec 断言一条闸门记录的规格：5 秒 / 1 条 / 9:16、带计价单位与单价、数量 × 单价 = 总价。
// 返回单价（调用方用它证明「受理后改价不影响卡上的数字」）。
func checkGateSpec(t *testing.T, rec map[string]any) int64 {
	t.Helper()
	spec, _ := rec["spec"].(map[string]any)
	if spec == nil {
		t.Fatalf("闸门记录应带规格：%v", rec)
	}
	if gateNum(spec, "durationSec") != 5 || gateNum(spec, "count") != 1 || gateStr(spec, "aspectRatio") != "9:16" {
		t.Fatalf("规格应是 5 秒 / 1 条 / 9:16：%v", spec)
	}
	if gateStr(spec, "priceUnit") == "" || gateNum(spec, "fenPerUnit") <= 0 {
		t.Fatalf("规格应带计价单位与单价：%v", spec)
	}
	est := gateNum(rec, "estFen")
	if est <= 0 || gateNum(spec, "units")*gateNum(spec, "fenPerUnit") != est {
		t.Fatalf("「数量 × 单价」应等于总价 %d：%v", est, spec)
	}
	return gateNum(spec, "fenPerUnit")
}

func TestGateE2E_付费闸门端到端(t *testing.T) {
	if _, err := resources.Postgres(); err != nil {
		t.Skipf("没有 PG 二进制：%v", err)
	}
	up := newGateFakeUpstream(t)
	t.Setenv("SEEAITV_DEV_ALLOW_PRIVATE_NETWORK", "true") // 假上游在 127.0.0.1
	dir, err := os.MkdirTemp("", "gate_e2e_")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	rt, call := gateBootAt(t, dir)
	closed := false
	defer func() {
		if !closed {
			rt.Close(context.Background())
		}
	}()
	ok2xx := func(what string, code int, out map[string]any) {
		t.Helper()
		if code/100 != 2 {
			t.Fatalf("%s：HTTP %d %v", what, code, out)
		}
	}

	// ① 配上游：厂商 + 视频模型 + 能力绑定；闸门里给这个模型一个单价（元以分计）。
	// 假上游在本机回环地址，要开「允许出网到内网地址」（设置项，重启生效 —— 下面⑤的重启正好让它生效）。
	code, out := call(http.MethodPut, "/api/v1/settings", map[string]any{"provider.allow_private_network": true})
	ok2xx("允许内网上游", code, out)
	code, out = call(http.MethodPut, "/api/v1/admin/models/providers", map[string]any{
		"code": "gatefake", "name": "闸门假上游", "adapterType": "configurable_http", "baseUrl": up.URL,
		"authType": "bearer", "apiKey": map[string]string{"action": "replace", "value": "sk-gate-e2e-123456"},
		"connectTimeoutMs": 5000, "requestTimeoutMs": 60000, "idleTimeoutMs": 60000, "maxRetries": 0,
		"maxConcurrent": 3, "status": "enabled",
	})
	ok2xx("建厂商", code, out)
	// 模型要先以「停用」建出来、绑上操作，才能启用（没有任何已绑定的操作就启用会被拒绝）。
	videoModel := func(status string) map[string]any {
		return map[string]any{
			"code": "gate_video", "name": "闸门视频", "providerCode": "gatefake", "domain": "video",
			"upstreamModelCode": "fake-video", "apiProtocol": "openai_video", "submitPath": "/v1/videos",
			"queryPath": "/v1/videos/{taskId}", "estSeconds": 60, "status": status, "sort": 1, "maxDurationSec": 12,
		}
	}
	code, out = call(http.MethodPut, "/api/v1/admin/models/", videoModel("disabled"))
	ok2xx("建模型", code, out)
	code, out = call(http.MethodPost, "/api/v1/admin/model-templates/recommend-bindings/gate_video", nil)
	ok2xx("推荐绑定", code, out)
	code, out = call(http.MethodPut, "/api/v1/admin/models/", videoModel("enabled"))
	ok2xx("启用模型", code, out)
	code, out = call(http.MethodPut, "/api/v1/gate/policies/gate_video", map[string]any{"fenPerUnit": 6})
	ok2xx("设闸门单价", code, out)

	code, out = call(http.MethodGet, "/api/v1/gate/config", nil)
	ok2xx("闸门配置", code, out)
	if out["enabled"] != true {
		t.Fatalf("闸门默认应开启：%v", out)
	}

	code, out = call(http.MethodPost, "/api/v1/projects", map[string]any{"name": "闸门端到端"})
	ok2xx("建项目", code, out)
	projectID := gateStr(out, "id")

	nextKey := 0
	accept := func(text string) (int, map[string]any) {
		nextKey++
		return call(http.MethodPost, "/api/v1/generations", map[string]any{
			"projectId": projectID, "nodeId": "n_video_1", "operation": "text2video", "modelCode": "gate_video",
			"count": 1, "durationSec": 5, "text": text,
			"params": map[string]any{"aspect_ratio": "9:16"}, "inputs": []any{},
		}, "Idempotency-Key", fmt.Sprintf("gate-e2e-%d", nextKey))
	}

	// ② 受理：停在等待批准，上游一次没碰。
	const prompt = "四条狗站在老卫生室门口，镜头缓慢推近，不要字幕"
	code, out = accept(prompt)
	ok2xx("受理", code, out)
	genID := gateStr(out, "id")
	if gateStr(out, "status") != "awaiting_approval" {
		t.Fatalf("视频受理后应停在等待批准：%v", out)
	}
	time.Sleep(3 * time.Second) // 给队列与执行器留出"本该动手"的时间
	if n := up.submits.Load(); n != 0 {
		t.Fatalf("未批准前上游不该被提交，实际 %d 次", n)
	}
	code, out = call(http.MethodGet, "/api/v1/generations/"+genID, nil)
	ok2xx("查任务", code, out)
	if gateStr(out, "status") != "awaiting_approval" {
		t.Fatalf("等了几秒仍应是等待批准：%v", out)
	}

	// ③ 待批准列表与详情：批准要带的内容哈希从这里拿。
	code, out = call(http.MethodGet, "/api/v1/gate/pending", nil)
	ok2xx("待批准列表", code, out)
	items, _ := out["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("应有 1 条待批准：%v", out)
	}
	view, _ := items[0].(map[string]any)
	hash := gateStr(view, "contentHash")
	if hash == "" || gateStr(view, "generationId") != genID {
		t.Fatalf("待批准视图不对：%v", view)
	}
	if !strings.Contains(gateStr(view, "effectivePrompt"), "老卫生室") {
		t.Fatalf("审批页应展示将发给上游的提示词：%v", view["effectivePrompt"])
	}
	// 审批卡的规格与算式（M2b）：不只给一个总价 —— 时长、条数、画幅都在，且「数量 × 单价 = 总价」。
	spec1 := checkGateSpec(t, view)

	// 受理之后改了单价：已经摆在卡上的规格与总价不变（批准的是当时看到的那一版）。
	code, out = call(http.MethodPut, "/api/v1/gate/policies/gate_video", map[string]any{"fenPerUnit": 600})
	ok2xx("改闸门单价", code, out)
	code, out = call(http.MethodGet, "/api/v1/gate/pending", nil)
	ok2xx("改价后的待批准列表", code, out)
	repriced, _ := out["items"].([]any)
	if len(repriced) != 1 {
		t.Fatalf("改价后仍应有 1 条待批准：%v", out)
	}
	if after, _ := repriced[0].(map[string]any); checkGateSpec(t, after) != spec1 ||
		gateNum(after, "estFen") != gateNum(view, "estFen") {
		t.Fatalf("受理后改单价，卡上的单价 / 总价不该变：之前 %v 之后 %v", view, after)
	}

	// ④ 同内容再来一次（换了幂等键，模拟另一个入口）：被拦，并指向已有任务。
	code, out = accept(prompt)
	if code != http.StatusConflict {
		t.Fatalf("同内容进行中再受理应 409，实际 %d %v", code, out)
	}
	if c, _ := out["code"].(float64); int(c) != 40990 {
		t.Fatalf("应是 40990（GATE_DUPLICATE_LIVE）：%v", out)
	}
	if d, _ := out["details"].(map[string]any); gateStr(d, "existingId") != genID {
		t.Fatalf("应指向已有任务 %s：%v", genID, out)
	}

	// ⑤ 重启：等待批准的任务在库里，重启后一样在。
	rt.Close(context.Background())
	closed = true
	rt, call = gateBootAt(t, dir)
	closed = false
	code, out = call(http.MethodGet, "/api/v1/gate/pending", nil)
	ok2xx("重启后待批准列表", code, out)
	if items, _ := out["items"].([]any); len(items) != 1 {
		t.Fatalf("重启后仍应有 1 条待批准：%v", out)
	}
	time.Sleep(3 * time.Second)
	if n := up.submits.Load(); n != 0 {
		t.Fatalf("重启也不该把未批准的任务送上游，实际 %d 次", n)
	}

	// ⑥ 内容哈希不对：拒绝（批准的必须是界面上看到的那一份）。
	code, out = call(http.MethodPost, "/api/v1/generations/"+genID+"/approve", map[string]any{"contentHash": "0000"})
	if code != http.StatusConflict {
		t.Fatalf("哈希不符应 409，实际 %d %v", code, out)
	}

	// ⑦ 批准 → 排队 → 上游恰好提交 1 次 → 成功。
	code, out = call(http.MethodPost, "/api/v1/generations/"+genID+"/approve", map[string]any{"contentHash": hash, "note": "e2e"})
	ok2xx("批准", code, out)
	if gateStr(out, "decision") != "approved" {
		t.Fatalf("批准后的视图不对：%v", out)
	}
	deadline := time.Now().Add(2 * time.Minute)
	status := ""
	for time.Now().Before(deadline) {
		_, out = call(http.MethodGet, "/api/v1/generations/"+genID, nil)
		if status = gateStr(out, "status"); status == "success" || status == "failed" || status == "cancelled" {
			break
		}
		time.Sleep(time.Second)
	}
	if status != "success" {
		t.Fatalf("批准后应成功，实际 %q：%v", status, out)
	}
	if n := up.submits.Load(); n != 1 {
		t.Fatalf("批准后上游应恰好被提交 1 次，实际 %d 次", n)
	}
	// 重复批准没有副作用。
	code, out = call(http.MethodPost, "/api/v1/generations/"+genID+"/approve", map[string]any{"contentHash": hash})
	if code != http.StatusConflict {
		t.Fatalf("重复批准应 409，实际 %d %v", code, out)
	}

	// ⑧ 账本：这一笔在账上。
	code, out = call(http.MethodGet, "/api/v1/gate/ledger", nil)
	ok2xx("账本", code, out)
	rows, _ := out["items"].([]any)
	if len(rows) != 1 {
		t.Fatalf("账本应有 1 笔：%v", out)
	}
	// 账本里的规格与受理时一致（不是按改价之后的单价重算）。
	if row, _ := rows[0].(map[string]any); checkGateSpec(t, row) != spec1 {
		t.Fatalf("账本里的单价应仍是受理时的 %d：%v", spec1, rows[0])
	}

	// ⑨ 同内容已成功：不拦、不静默复用 —— 照常停在等待批准，并告诉你上次成片是哪个任务；驳回后上游次数不变。
	code, out = accept(prompt)
	ok2xx("再抽一次", code, out)
	again := gateStr(out, "id")
	if again == genID || gateStr(out, "status") != "awaiting_approval" {
		t.Fatalf("已成功的内容再受理应是新任务且等待批准：%v", out)
	}
	code, out = call(http.MethodGet, "/api/v1/generations/"+again+"/gate", nil)
	ok2xx("再抽的审批详情", code, out)
	rec, _ := out["record"].(map[string]any)
	if gateStr(rec, "prevSuccessId") != genID {
		t.Fatalf("审批卡应提示上次成功的任务 %s：%v", genID, rec)
	}
	code, out = call(http.MethodPost, "/api/v1/generations/"+again+"/reject", map[string]any{"note": "不重抽了"})
	ok2xx("驳回", code, out)
	_, out = call(http.MethodGet, "/api/v1/generations/"+again, nil)
	if gateStr(out, "status") != "cancelled" {
		t.Fatalf("驳回后应是已取消：%v", out)
	}
	time.Sleep(2 * time.Second)
	if n := up.submits.Load(); n != 1 {
		t.Fatalf("驳回不该再提交上游，实际共 %d 次", n)
	}
}
