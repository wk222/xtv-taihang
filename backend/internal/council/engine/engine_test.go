package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/li904338203/xtv/backend/internal/council/domain"
	"github.com/li904338203/xtv/backend/internal/council/engine"
)

const (
	// 能过机检的方案：开头结尾都有「无字幕」，没有引号台词和悬空词。
	cleanPlan  = "无字幕、无水印的干净画面。一只黑色太行犬四脚着地站在院子的地面上，镜头缓慢推近。结尾再次声明：无字幕。"
	revised    = "【修改稿】无字幕。黑狗四脚着地站在地面，镜头缓慢推近。再次声明：无字幕。"
	passReply  = `{"pass": true, "issues": [], "suggestions": []}`
	noSubtitle = "黑狗站在院子里，镜头缓慢推近。" // 机检必拦：首尾都没有无字幕声明
)

func failReply(issue string) string {
	b, _ := json.Marshal(map[string]any{"pass": false, "issues": []string{issue}, "suggestions": []string{}})
	return string(b)
}

// fakeSpeaker 按脚本回话，并记下每一次发言。
type fakeSpeaker struct {
	mu    sync.Mutex
	calls []engine.SpeakRequest
	fn    func(req engine.SpeakRequest) (string, error)
}

func (f *fakeSpeaker) Speak(ctx context.Context, req engine.SpeakRequest) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	f.mu.Unlock()
	return f.fn(req)
}

func (f *fakeSpeaker) count(kind engine.Kind, role string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c.Kind == kind && (role == "" || c.Role == role) {
			n++
		}
	}
	return n
}

func (f *fakeSpeaker) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// harness 把 fake 发言人与「每次落库都留一份快照」装在一起。
type harness struct {
	sp    *fakeSpeaker
	deps  engine.Deps
	mu    sync.Mutex
	saved [][]byte
}

func newHarness(fn func(req engine.SpeakRequest) (string, error)) *harness {
	h := &harness{sp: &fakeSpeaker{fn: fn}}
	h.deps = engine.Deps{
		Speaker: h.sp,
		Save: func(ctx context.Context, run *domain.Run) error {
			b, err := json.Marshal(run)
			if err != nil {
				return err
			}
			h.mu.Lock()
			h.saved = append(h.saved, b)
			h.mu.Unlock()
			return nil
		},
		Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) },
	}
	return h
}

func (h *harness) saveCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.saved)
}

// lastSavedEqualsFinal 最后一次落库的内容必须就是最终的记录（收尾没有漏落库）。
func (h *harness) lastSavedEqualsFinal(t *testing.T, run *domain.Run) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.saved) == 0 {
		t.Fatal("一次都没有落库")
	}
	want, _ := json.Marshal(run)
	if string(h.saved[len(h.saved)-1]) != string(want) {
		t.Fatalf("最后一次落库与最终记录不一致\n落库: %s\n最终: %s", h.saved[len(h.saved)-1], want)
	}
}

func newRun(input string, mods ...func(*domain.Config)) *domain.Run {
	cfg := domain.NewConfig("test-model", 3, "", 2, "enforce")
	for _, m := range mods {
		m(&cfg)
	}
	return &domain.Run{
		ID: 42, GenerationID: 7, Status: domain.StatusRunning, Version: domain.Version,
		Config: cfg, Input: input, Rounds: []domain.Round{}, StartedAt: time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC),
	}
}

// allPass 所有评审都说通过；修改员（不应被叫到）说话就报错。
func allPass(t *testing.T) func(engine.SpeakRequest) (string, error) {
	return func(req engine.SpeakRequest) (string, error) {
		if req.Kind == engine.KindReviser {
			t.Errorf("不该叫修改员")
			return "", errors.New("不该叫修改员")
		}
		return passReply, nil
	}
}

func TestRun_一轮全票通过(t *testing.T) {
	h := newHarness(allPass(t))
	run := newRun(cleanPlan)
	if err := engine.Run(context.Background(), h.deps, run); err != nil {
		t.Fatal(err)
	}
	if run.Status != domain.StatusDone || run.Verdict != domain.VerdictReady || run.Note != "" {
		t.Fatalf("应当 done/READY：%s/%s/%s", run.Status, run.Verdict, run.Note)
	}
	if len(run.Rounds) != 1 || run.Rounds[0].Revision != nil || !run.Rounds[0].Passed || !run.Rounds[0].Done() {
		t.Fatalf("应当只有一轮、没改、通过：%+v", run.Rounds)
	}
	if run.FinalText != cleanPlan || run.FinalHash != domain.PlanHash(cleanPlan) {
		t.Fatalf("定稿应当就是输入：%q %s", run.FinalText, run.FinalHash)
	}
	if run.FinishedAt == nil || !run.Lint.OK() {
		t.Fatalf("应当有结束时间且定稿机检通过：%v %+v", run.FinishedAt, run.Lint)
	}
	ops := run.Rounds[0].Opinions
	if len(ops) != 3 || ops[0].Role != "编剧" || ops[1].Role != "导演" || ops[2].Role != "审片员" {
		t.Fatalf("三位评审按内置顺序排列：%+v", ops)
	}
	for _, op := range ops {
		if !op.Passed || op.PlanHash != domain.PlanHash(cleanPlan) {
			t.Fatalf("裁决应当通过并带着所评方案的哈希：%+v", op)
		}
	}
	if h.sp.total() != 3 {
		t.Fatalf("只该问三位评审各一次，实际 %d 次", h.sp.total())
	}
	// 每步落库：轮开始 1 次 + 每位评审回话 1 次 + 收尾 1 次。
	if h.saveCount() != 5 {
		t.Fatalf("应落库 5 次，实际 %d", h.saveCount())
	}
	h.lastSavedEqualsFinal(t, run)
}

func TestRun_评审提意见_修改后下一轮通过(t *testing.T) {
	var reviserUser string
	h := newHarness(func(req engine.SpeakRequest) (string, error) {
		switch {
		case req.Kind == engine.KindReviser:
			reviserUser = req.User
			return "```\n" + revised + "\n```", nil
		case req.Round == 1 && req.Role == "导演":
			return failReply("镜头2 - 空间关系不清 - 写明狗在台阶下"), nil
		default:
			return passReply, nil
		}
	})
	run := newRun(cleanPlan)
	if err := engine.Run(context.Background(), h.deps, run); err != nil {
		t.Fatal(err)
	}
	if run.Verdict != domain.VerdictReady || len(run.Rounds) != 2 {
		t.Fatalf("应当两轮后 READY：%s %d 轮", run.Verdict, len(run.Rounds))
	}
	r1, r2 := run.Rounds[0], run.Rounds[1]
	if r1.Passed || r1.Revision == nil || r1.Revision.Text != revised || r1.Revision.Unreviewed {
		t.Fatalf("第一轮应当没过、改成 revised（已去围栏）：%+v", r1)
	}
	if r2.PlanIn != revised || !r2.Passed || r2.Revision != nil {
		t.Fatalf("第二轮应当拿修改稿去评并通过：%+v", r2)
	}
	for _, op := range r2.Opinions {
		if op.PlanHash != domain.PlanHash(revised) {
			t.Fatalf("第二轮的裁决评的应当是修改稿：%+v", op)
		}
	}
	if run.FinalText != revised {
		t.Fatalf("定稿应当是修改稿：%q", run.FinalText)
	}
	if !strings.Contains(reviserUser, "【导演】\n- 镜头2 - 空间关系不清") || strings.Contains(reviserUser, "【编剧】") {
		t.Fatalf("修改员应当只看到未通过的导演的必改项：\n%s", reviserUser)
	}
	if !strings.Contains(reviserUser, cleanPlan) || !strings.Contains(reviserUser, "需求单") {
		t.Fatalf("修改员应当看到需求单与当前稿：\n%s", reviserUser)
	}
	for _, c := range h.sp.calls {
		if c.Kind == engine.KindCritic && c.Round == 2 && !strings.Contains(c.User, revised) {
			t.Fatalf("第二轮评审应当评修改稿：%s", c.User)
		}
		if c.Model != "test-model" || c.RunID != 42 {
			t.Fatalf("发言请求应带着模型与记录号：%+v", c)
		}
	}
	if h.sp.count(engine.KindCritic, "") != 6 || h.sp.count(engine.KindReviser, "") != 1 {
		t.Fatalf("应当评 6 次、改 1 次")
	}
	h.lastSavedEqualsFinal(t, run)
}

func TestRun_机检错误拦住评审通过的方案(t *testing.T) {
	var reviserUser string
	h := newHarness(func(req engine.SpeakRequest) (string, error) {
		if req.Kind == engine.KindReviser {
			reviserUser = req.User
			return revised, nil
		}
		return passReply, nil // 评审员都放行，但机检过不了
	})
	run := newRun(noSubtitle)
	if err := engine.Run(context.Background(), h.deps, run); err != nil {
		t.Fatal(err)
	}
	if run.Verdict != domain.VerdictReady || len(run.Rounds) != 2 {
		t.Fatalf("应当修好机检后两轮 READY：%s %d 轮", run.Verdict, len(run.Rounds))
	}
	if run.Rounds[0].Lint.OK() || run.Rounds[0].Passed {
		t.Fatalf("第一轮机检应当有错且不通过：%+v", run.Rounds[0])
	}
	if !strings.Contains(reviserUser, "【机检】") || !strings.Contains(reviserUser, "无字幕") {
		t.Fatalf("修改员应当看到机检必改项：\n%s", reviserUser)
	}
	if !run.Rounds[1].Lint.OK() || !run.Lint.OK() {
		t.Fatalf("修改稿机检应当通过")
	}
}

func TestRun_机检模式off_不拦(t *testing.T) {
	h := newHarness(allPass(t))
	run := newRun(noSubtitle, func(c *domain.Config) { c.LintMode = domain.LintOff })
	if err := engine.Run(context.Background(), h.deps, run); err != nil {
		t.Fatal(err)
	}
	if run.Verdict != domain.VerdictReady || len(run.Rounds) != 1 {
		t.Fatalf("机检关掉时只看评审：%s %d 轮", run.Verdict, len(run.Rounds))
	}
}

func TestRun_轮数用完_BLOCKED仍带最后一稿(t *testing.T) {
	var n atomic.Int32
	h := newHarness(func(req engine.SpeakRequest) (string, error) {
		if req.Kind == engine.KindReviser {
			return "无字幕。第" + string(rune('0'+n.Add(1))) + "稿。无字幕。", nil
		}
		return failReply("总有毛病"), nil
	})
	run := newRun(cleanPlan)
	if err := engine.Run(context.Background(), h.deps, run); err != nil {
		t.Fatal(err)
	}
	if run.Status != domain.StatusDone || run.Verdict != domain.VerdictBlocked || run.Note != domain.NoteRoundsExhausted {
		t.Fatalf("应当 done/BLOCKED/rounds_exhausted：%s/%s/%s", run.Status, run.Verdict, run.Note)
	}
	if len(run.Rounds) != 3 {
		t.Fatalf("应当跑满 3 轮，实际 %d", len(run.Rounds))
	}
	last := run.Rounds[2]
	if last.Revision == nil || !last.Revision.Unreviewed {
		t.Fatalf("最后一轮的修改稿应当标「未经评审」：%+v", last.Revision)
	}
	for i := 0; i < 2; i++ {
		if run.Rounds[i].Revision.Unreviewed {
			t.Fatalf("前两轮的修改稿都再评过了：第 %d 轮", i+1)
		}
	}
	if run.FinalText != "无字幕。第3稿。无字幕。" || run.FinalHash != domain.PlanHash(run.FinalText) {
		t.Fatalf("BLOCKED 也要给最后一稿：%q", run.FinalText)
	}
	if h.sp.total() != 12 {
		t.Fatalf("3 轮 × (3 评审 + 1 修改) = 12 次，实际 %d", h.sp.total())
	}
	h.lastSavedEqualsFinal(t, run)
}

func TestRun_修改员没改动_提前结束不再烧钱(t *testing.T) {
	h := newHarness(func(req engine.SpeakRequest) (string, error) {
		if req.Kind == engine.KindReviser {
			return "\n" + cleanPlan + "\n\n", nil // 只多了空白
		}
		return failReply("嫌它不够好"), nil
	})
	run := newRun(cleanPlan)
	if err := engine.Run(context.Background(), h.deps, run); err != nil {
		t.Fatal(err)
	}
	if run.Verdict != domain.VerdictBlocked || run.Note != domain.NoteNoChange || len(run.Rounds) != 1 {
		t.Fatalf("应当一轮后 BLOCKED/no_change：%s/%s/%d 轮", run.Verdict, run.Note, len(run.Rounds))
	}
	if h.sp.total() != 4 {
		t.Fatalf("3 评审 + 1 修改 = 4 次，实际 %d", h.sp.total())
	}
}

func TestRun_评审回复读不出来_重问一次格式(t *testing.T) {
	var asked atomic.Int32
	h := newHarness(func(req engine.SpeakRequest) (string, error) {
		if req.Role == "编剧" && asked.Add(1) == 1 {
			return "我觉得挺好的，没什么问题。", nil // 没给 JSON
		}
		if req.Role == "编剧" && !strings.Contains(req.User, "合法的 JSON") {
			t.Errorf("重问时应带上格式提醒：%s", req.User)
		}
		return passReply, nil
	})
	run := newRun(cleanPlan)
	if err := engine.Run(context.Background(), h.deps, run); err != nil {
		t.Fatal(err)
	}
	if run.Verdict != domain.VerdictReady || h.sp.count(engine.KindCritic, "编剧") != 2 {
		t.Fatalf("编剧应当被问两次后通过：%s，问了 %d 次", run.Verdict, h.sp.count(engine.KindCritic, "编剧"))
	}
}

func TestRun_评审始终读不出来_按不通过(t *testing.T) {
	h := newHarness(func(req engine.SpeakRequest) (string, error) {
		if req.Kind == engine.KindReviser {
			return revised, nil
		}
		if req.Role == "导演" {
			return "好的好的", nil
		}
		return passReply, nil
	})
	run := newRun(cleanPlan, func(c *domain.Config) { c.Rounds = 1 })
	if err := engine.Run(context.Background(), h.deps, run); err != nil {
		t.Fatal(err)
	}
	if run.Verdict != domain.VerdictBlocked {
		t.Fatalf("读不出来的评审按不通过，不能放行：%s", run.Verdict)
	}
	var found bool
	for _, op := range run.Rounds[0].Opinions {
		if op.Role == "导演" {
			found = true
			if op.Passed || op.Note != "parse_error" {
				t.Fatalf("导演应当是不通过 + parse_error：%+v", op)
			}
		}
	}
	if !found {
		t.Fatal("记录里缺导演的裁决")
	}
	// 导演被问了 1 + parseRetries 次。
	if got := h.sp.count(engine.KindCritic, "导演"); got != 2 {
		t.Fatalf("导演应当问两次，实际 %d", got)
	}
}

func TestRun_发言失败_中断保留已完成轮次_再跑接着来(t *testing.T) {
	var failRound2 atomic.Bool
	failRound2.Store(true)
	h := newHarness(func(req engine.SpeakRequest) (string, error) {
		switch {
		case req.Kind == engine.KindReviser:
			return revised, nil
		case req.Round == 1:
			return failReply("需要改"), nil
		case req.Role == "导演" && failRound2.Load():
			return "", errors.New("上游 502")
		}
		return passReply, nil
	})
	run := newRun(cleanPlan)
	err := engine.Run(context.Background(), h.deps, run)
	if err == nil || !strings.Contains(err.Error(), "评审「导演」没有回话") || !strings.Contains(err.Error(), "上游 502") {
		t.Fatalf("应当报出是谁没回话与原因：%v", err)
	}
	if run.Status != domain.StatusRunning || run.Verdict != "" {
		t.Fatalf("中途失败时状态留给调用方定：%s/%s", run.Status, run.Verdict)
	}
	if len(run.Rounds) != 2 || !run.Rounds[0].Done() || run.Rounds[1].Done() {
		t.Fatalf("第一轮完整、第二轮未完成：%+v", run.Rounds)
	}
	if run.Plan() != revised {
		t.Fatalf("当前方案应当是第一轮的修改稿")
	}
	if run.FinalText != revised {
		t.Fatalf("中途失败时记录里的「最好方案」应当是已完成的修改稿：%q", run.FinalText)
	}

	// 恢复后续跑：第一轮不重来（不再叫修改员），未完成的第二轮丢掉重评。
	failRound2.Store(false)
	before := h.sp.count(engine.KindReviser, "")
	if err := engine.Run(context.Background(), h.deps, run); err != nil {
		t.Fatal(err)
	}
	if run.Verdict != domain.VerdictReady || len(run.Rounds) != 2 {
		t.Fatalf("续跑后应当两轮 READY：%s %d 轮", run.Verdict, len(run.Rounds))
	}
	if h.sp.count(engine.KindReviser, "") != before {
		t.Fatalf("续跑不该重新叫修改员")
	}
	if run.Rounds[1].PlanIn != revised || len(run.Rounds[1].Opinions) != 3 {
		t.Fatalf("续跑的第二轮应当重新评出三份裁决：%+v", run.Rounds[1])
	}
}

func TestRun_续跑时最后一轮已经通过_直接收尾(t *testing.T) {
	h := newHarness(func(req engine.SpeakRequest) (string, error) {
		t.Errorf("不该再有任何发言")
		return "", errors.New("不该发言")
	})
	run := newRun(cleanPlan)
	done := time.Date(2026, 11, 29, 11, 30, 0, 0, time.UTC)
	run.Rounds = []domain.Round{{
		Index: 1, PlanIn: cleanPlan, PlanHash: domain.PlanHash(cleanPlan), Passed: true,
		Opinions:  []domain.Opinion{{Role: "编剧", Passed: true}, {Role: "导演", Passed: true}},
		StartedAt: done, FinishedAt: &done,
	}}
	if err := engine.Run(context.Background(), h.deps, run); err != nil {
		t.Fatal(err)
	}
	if run.Verdict != domain.VerdictReady || run.Status != domain.StatusDone || run.FinalText != cleanPlan {
		t.Fatalf("应当直接收尾为 READY：%+v", run)
	}
	h.lastSavedEqualsFinal(t, run)
}

func TestRun_续跑时轮数已用完_直接BLOCKED(t *testing.T) {
	h := newHarness(func(req engine.SpeakRequest) (string, error) {
		t.Errorf("不该再有任何发言")
		return "", errors.New("不该发言")
	})
	run := newRun(cleanPlan, func(c *domain.Config) { c.Rounds = 1 })
	done := time.Date(2026, 11, 29, 11, 30, 0, 0, time.UTC)
	run.Rounds = []domain.Round{{
		Index: 1, PlanIn: cleanPlan, PlanHash: domain.PlanHash(cleanPlan),
		Revision: &domain.Revision{Text: revised, Unreviewed: true}, StartedAt: done, FinishedAt: &done,
	}}
	if err := engine.Run(context.Background(), h.deps, run); err != nil {
		t.Fatal(err)
	}
	if run.Verdict != domain.VerdictBlocked || run.Note != domain.NoteRoundsExhausted || run.FinalText != revised {
		t.Fatalf("应当 BLOCKED/rounds_exhausted 且定稿是修改稿：%+v", run)
	}
}

func TestRun_被叫停_不再继续发言(t *testing.T) {
	h := newHarness(func(req engine.SpeakRequest) (string, error) { return failReply("有问题"), nil })
	h.deps.ShouldStop = func(ctx context.Context) error {
		if h.sp.total() >= 2 { // 两位评审说完就叫停
			return engine.ErrStopped
		}
		return nil
	}
	run := newRun(cleanPlan)
	err := engine.Run(context.Background(), h.deps, run)
	if !errors.Is(err, engine.ErrStopped) {
		t.Fatalf("应当返回 ErrStopped：%v", err)
	}
	if h.sp.count(engine.KindReviser, "") != 0 {
		t.Fatalf("叫停后不该再叫修改员")
	}
	if run.Status != domain.StatusRunning {
		t.Fatalf("状态留给调用方定：%s", run.Status)
	}
}

func TestRun_开会前就被叫停_一次都不发言(t *testing.T) {
	h := newHarness(func(req engine.SpeakRequest) (string, error) { return passReply, nil })
	h.deps.ShouldStop = func(ctx context.Context) error { return engine.ErrStopped }
	run := newRun(cleanPlan)
	if err := engine.Run(context.Background(), h.deps, run); !errors.Is(err, engine.ErrStopped) {
		t.Fatalf("应当返回 ErrStopped：%v", err)
	}
	if h.sp.total() != 0 || h.saveCount() != 0 || len(run.Rounds) != 0 {
		t.Fatalf("什么都不该发生：%d 次发言、%d 次落库、%d 轮", h.sp.total(), h.saveCount(), len(run.Rounds))
	}
}

func TestRun_落库失败_立刻停下不再花钱(t *testing.T) {
	h := newHarness(func(req engine.SpeakRequest) (string, error) { return failReply("有问题"), nil })
	var saves atomic.Int32
	h.deps.Save = func(ctx context.Context, run *domain.Run) error {
		if saves.Add(1) >= 2 {
			return errors.New("数据库连不上")
		}
		return nil
	}
	run := newRun(cleanPlan, func(c *domain.Config) { c.MaxParallel = 1 })
	err := engine.Run(context.Background(), h.deps, run)
	if err == nil || !strings.Contains(err.Error(), "记录评审进度失败") || !strings.Contains(err.Error(), "数据库连不上") {
		t.Fatalf("应当报落库失败：%v", err)
	}
	if h.sp.count(engine.KindReviser, "") != 0 {
		t.Fatalf("落不了库就不该继续叫修改员")
	}
}

func TestRun_评审并行度受配置约束(t *testing.T) {
	for _, tc := range []struct {
		name     string
		parallel int
		wantMax  int32
	}{{"串行", 1, 1}, {"两路并行", 2, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			var inflight, peak atomic.Int32
			h := newHarness(func(req engine.SpeakRequest) (string, error) {
				cur := inflight.Add(1)
				defer inflight.Add(-1)
				for {
					p := peak.Load()
					if cur <= p || peak.CompareAndSwap(p, cur) {
						break
					}
				}
				if req.Role == "编剧" {
					time.Sleep(80 * time.Millisecond) // 编剧慢，导演先回：记录里仍按内置顺序排
				} else {
					time.Sleep(20 * time.Millisecond)
				}
				return passReply, nil
			})
			run := newRun(cleanPlan, func(c *domain.Config) { c.MaxParallel = tc.parallel })
			if err := engine.Run(context.Background(), h.deps, run); err != nil {
				t.Fatal(err)
			}
			if peak.Load() != tc.wantMax {
				t.Fatalf("同时发言的峰值应为 %d，实际 %d", tc.wantMax, peak.Load())
			}
			ops := run.Rounds[0].Opinions
			if len(ops) != 3 || ops[0].Role != "编剧" || ops[1].Role != "导演" || ops[2].Role != "审片员" {
				t.Fatalf("记录里仍按内置顺序排：%+v", ops)
			}
		})
	}
}

func TestRun_单次发言超时(t *testing.T) {
	h := newHarness(func(req engine.SpeakRequest) (string, error) { return passReply, nil })
	h.deps.Speaker = speakerFunc(func(ctx context.Context, req engine.SpeakRequest) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	h.deps.CallTimeout = 50 * time.Millisecond
	run := newRun(cleanPlan)
	start := time.Now()
	err := engine.Run(context.Background(), h.deps, run)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("应当是超时：%v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("超时应当很快返回")
	}
}

func TestRun_整场取消(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	h := newHarness(func(req engine.SpeakRequest) (string, error) {
		cancel()
		return failReply("有问题"), nil
	})
	run := newRun(cleanPlan)
	if err := engine.Run(ctx, h.deps, run); !errors.Is(err, context.Canceled) {
		t.Fatalf("应当是 context.Canceled：%v", err)
	}
	if h.sp.count(engine.KindReviser, "") != 0 {
		t.Fatalf("取消后不该再叫修改员")
	}
}

func TestRun_修改员什么都没给_报错(t *testing.T) {
	h := newHarness(func(req engine.SpeakRequest) (string, error) {
		if req.Kind == engine.KindReviser {
			return "```\n```", nil
		}
		return failReply("有问题"), nil
	})
	run := newRun(cleanPlan)
	err := engine.Run(context.Background(), h.deps, run)
	if err == nil || !strings.Contains(err.Error(), "修改员没有给出新方案") {
		t.Fatalf("应当报修改员没给方案：%v", err)
	}
}

func TestRun_配置不合法_拒绝(t *testing.T) {
	h := newHarness(allPass(t))
	for name, mod := range map[string]func(*domain.Config){
		"0轮":   func(c *domain.Config) { c.Rounds = 0 },
		"没评审":  func(c *domain.Config) { c.Critics = nil },
		"并行为0": func(c *domain.Config) { c.MaxParallel = 0 },
	} {
		if err := engine.Run(context.Background(), h.deps, newRun(cleanPlan, mod)); err == nil {
			t.Fatalf("%s：应当拒绝", name)
		}
	}
	if err := engine.Run(context.Background(), engine.Deps{}, newRun(cleanPlan)); err == nil {
		t.Fatal("缺发言人与记录器应当拒绝")
	}
	if h.sp.total() != 0 {
		t.Fatal("配置不合法时不该有任何发言")
	}
}

func TestRun_只配了一位评审(t *testing.T) {
	h := newHarness(allPass(t))
	run := newRun(cleanPlan, func(c *domain.Config) { c.Critics = []string{"导演"} })
	if err := engine.Run(context.Background(), h.deps, run); err != nil {
		t.Fatal(err)
	}
	if h.sp.total() != 1 || h.sp.calls[0].Role != "导演" {
		t.Fatalf("只该问导演一次：%+v", h.sp.calls)
	}
}

type speakerFunc func(ctx context.Context, req engine.SpeakRequest) (string, error)

func (f speakerFunc) Speak(ctx context.Context, req engine.SpeakRequest) (string, error) {
	return f(ctx, req)
}
