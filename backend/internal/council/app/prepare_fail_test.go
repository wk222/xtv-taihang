package app_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/li904338203/tabtv/backend/internal/council/app"
	"github.com/li904338203/tabtv/backend/internal/council/domain"
	"github.com/li904338203/tabtv/backend/internal/council/repo"
	genapp "github.com/li904338203/tabtv/backend/internal/generation/app"
	gendomain "github.com/li904338203/tabtv/backend/internal/generation/domain"
	"github.com/li904338203/tabtv/backend/internal/platform/settings"
	"github.com/li904338203/tabtv/backend/internal/transport/errcode"
	"github.com/li904338203/tabtv/backend/internal/transport/httpx"
)

// 准备阶段（开会之前）就被拒的任务：留一条失败的评审记录。
//
// 为什么：节点上看到的失败原因是生成域统一翻成的笼统文案（「生成失败，请稍后重试」），
// 具体原因只有评审记录能给用户看。不留记录，用户只知道失败了，不知道该改什么。

func TestSubmit_准备阶段的永久失败_留下失败记录_原因给用户看(t *testing.T) {
	long := strings.Repeat("字", domain.MaxInputRunes+1)
	cases := []struct {
		name      string
		setup     func(e *env)
		job       genapp.Job
		contains  string
		wantInput string // 记录里应当存的输入
	}{
		{"没有输入", nil, job(7), "没有可评审的文字", ""},
		{"只有空白", nil, job(7, "  \n \t "), "没有可评审的文字", ""},
		// 超长的输入不存进记录（可能有几十万字），记录里只留原因。
		{"输入太长", nil, job(7, long), "输入太长", ""},
		{"指定的发言模型不可用", func(e *env) { e.st.m[settings.CouncilModel] = "写错了的模型" },
			job(7, cleanPlan), "写错了的模型 不可用", cleanPlan},
		{"发言模型是评审会自己", func(e *env) { e.st.m[settings.CouncilModel] = domain.ModelCode },
			job(7, cleanPlan), "不能是评审会自己", cleanPlan},
		{"一个文本模型都没有", func(e *env) { e.models.list = nil; e.build() },
			job(7, cleanPlan), "没有可用的文本模型", cleanPlan},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, allPass)
			if c.setup != nil {
				c.setup(e)
			}
			res := submit(t, e, c.job)
			wantRejected(t, res, http.StatusBadRequest, c.contains)
			if e.speaker.total() != 0 {
				t.Fatalf("准备阶段被拒不该花一次发言，实际 %d 次", e.speaker.total())
			}

			run := e.store.get(7)
			if run.ID == 0 {
				t.Fatal("准备阶段被拒应当留下一条失败记录，让用户看得到原因")
			}
			if run.Status != domain.StatusFailed || run.Note != domain.NoteNotStarted || run.FinishedAt == nil {
				t.Fatalf("记录应当是 failed、note=not_started、有结束时间：%+v", run)
			}
			if run.Error != res.Message {
				t.Fatalf("记录里的原因应当就是给用户看的那句：%q ≠ %q", run.Error, res.Message)
			}
			if run.Verdict != "" || len(run.Rounds) != 0 {
				t.Fatalf("一轮都没开过：不该有结论与轮次：%+v", run)
			}
			if run.Input != c.wantInput {
				t.Fatalf("记录里的输入应当是 %q，实际 %.40q", c.wantInput, run.Input)
			}
			if run.WorkspaceID != wsID {
				t.Fatalf("记录要归属任务的工作区（接口按工作区取）：%d", run.WorkspaceID)
			}
			if len(run.Config.Critics) == 0 || run.Config.Rounds == 0 {
				t.Fatalf("配置要完整（接口契约里 critics 是数组、rounds ≥ 1）：%+v", run.Config)
			}

			// 评审抽屉读的就是这个接口。
			got, err := e.svc.Detail(context.Background(), wsID, 7)
			if err != nil || got.Status != domain.StatusFailed || got.Error != res.Message {
				t.Fatalf("接口应当读得到失败原因：%+v %v", got, err)
			}
		})
	}
}

// 这条记录是「没开过会」，不是「开到一半失败」：同一个任务再次到达执行器时不能被当成续开
// （续开会拿着空输入、没有可用的发言模型开出一场空会）。
func TestSubmit_准备阶段被拒过的任务_再次提交仍是同一个原因_不会开出空会(t *testing.T) {
	e := newEnv(t, allPass)
	e.st.m[settings.CouncilModel] = "写错了的模型"
	wantRejected(t, submit(t, e, job(7, cleanPlan)), http.StatusBadRequest, "写错了的模型 不可用")

	// 设置后来改好了，同一个任务再来：照旧被拒，原因不变，也没有发过言。
	e.st.m[settings.CouncilModel] = "text-a"
	res := submit(t, e, job(7, cleanPlan))
	wantRejected(t, res, http.StatusBadRequest, "写错了的模型 不可用")
	if e.speaker.total() != 0 {
		t.Fatalf("不该开出一场会：发言 %d 次", e.speaker.total())
	}
	if run := e.store.get(7); run.Status != domain.StatusFailed || run.Note != domain.NoteNotStarted || len(run.Rounds) != 0 {
		t.Fatalf("记录应当原样不变：%+v", run)
	}

	// 对照：开到一半失败的记录（note 不是 not_started）仍然能续开 —— 见 TestSubmit_发言失败_可重试_重试时接着开。
}

// 值得重试的准备阶段失败（读库出错之类）不留记录：重试时照常建记录、开会。
func TestSubmit_准备阶段的临时失败_不留记录_重试照常开会(t *testing.T) {
	e := newEnv(t, allPass)
	e.models.err = errors.New("pg: 连接被拒绝")
	e.build()
	wantRejected(t, submit(t, e, job(7, cleanPlan)), http.StatusServiceUnavailable, "读取模型列表失败")
	if len(e.store.runs) != 0 {
		t.Fatalf("临时失败不该留记录（重试时会正常建）：%+v", e.store.runs)
	}

	e.models.err = nil
	e.build()
	res := submit(t, e, job(7, cleanPlan))
	if res.Outcome != gendomain.SubmitCompleted {
		t.Fatalf("重试应当正常开完：%+v", res)
	}
	if run := e.store.get(7); run.Status != domain.StatusDone || run.Note == domain.NoteNotStarted {
		t.Fatalf("记录应当是正常开完的：%+v", run)
	}
}

// 留记录时库写不进去：仍按原来的原因拒绝（不能因为「记录没留成」换成别的错误，更不能把底层原因给用户看）。
func TestSubmit_留失败记录时建记录失败_仍按原来的原因拒绝(t *testing.T) {
	e := newEnv(t, allPass)
	e.store.beginErr = errors.New("pg: 连接断了 host=10.0.0.5 password=hunter2")
	res := submit(t, e, job(7))
	wantRejected(t, res, http.StatusBadRequest, "没有可评审的文字")
	for _, leak := range []string{"pg:", "10.0.0.5", "hunter2"} {
		if strings.Contains(res.Message, leak) {
			t.Fatalf("底层原因不该给用户看：%s", res.Message)
		}
	}
}

// racyStore 让 prepare 第一次查记录时「还没有」，而随后别处刚好把记录建好了（并发的两次提交）。
type racyStore struct {
	*memStore
	mu    sync.Mutex
	asked bool
}

func (r *racyStore) ByGeneration(ctx context.Context, gen int64) (domain.Run, error) {
	r.mu.Lock()
	first := !r.asked
	r.asked = true
	r.mu.Unlock()
	if first {
		return domain.Run{}, repo.ErrNotFound
	}
	return r.memStore.ByGeneration(ctx, gen)
}

// 别处已经给这个任务建好了记录（正在开会）：被拒的这一边不能把人家的记录收尾成失败。
func TestSubmit_留失败记录时别处已经建好了记录_不动它(t *testing.T) {
	e := newEnv(t, allPass)
	ctx := context.Background()
	if _, created, err := e.store.Begin(ctx, domain.Run{
		ID: 5, WorkspaceID: wsID, GenerationID: 7, Status: domain.StatusRunning, Version: domain.Version,
		Config: domain.NewConfig("text-a", 3, "编剧,导演", 2, "enforce"), Input: cleanPlan, Rounds: []domain.Round{},
	}); err != nil || !created {
		t.Fatalf("预先建记录失败：%v %v", created, err)
	}
	svc := app.New(&racyStore{memStore: e.store}, e.gens, e.models, e.st, e.speaker,
		func() int64 { return 9001 }, slog.New(slog.NewTextHandler(io.Discard, nil)))

	res, err := svc.Submit(ctx, job(7)) // 没有输入：本来会被拒
	if err != nil {
		t.Fatal(err)
	}
	wantRejected(t, res, http.StatusBadRequest, "没有可评审的文字")
	run := e.store.get(7)
	if run.ID != 5 || run.Status != domain.StatusRunning || run.Note != "" || run.Error != "" || run.FinishedAt != nil {
		t.Fatalf("别人的记录应当原样留着（进行中）：%+v", run)
	}
}

// ---------------------------------------------------------------- 按记录号取

func TestDetailByRun_按记录号取_别的工作区与不存在都按404(t *testing.T) {
	e := newEnv(t, allPass)
	submit(t, e, job(7, cleanPlan))
	ctx := context.Background()

	run, err := e.svc.DetailByRun(ctx, wsID, 9001)
	if err != nil || run.GenerationID != 7 || run.Verdict != domain.VerdictReady || run.FinalText != cleanPlan {
		t.Fatalf("应当按记录号取到评审记录：%+v %v", run, err)
	}
	for name, c := range map[string]struct{ ws, id int64 }{
		"别的工作区": {wsID + 1, 9001}, "记录号不存在": {wsID, 12345},
	} {
		_, err := e.svc.DetailByRun(ctx, c.ws, c.id)
		var be *httpx.BizError
		// 两种情况的文案必须一字不差：差一个字，调用方就能分辨「别人的记录」与「根本没有」。
		if !errors.As(err, &be) || be.Code != errcode.NotFound || err.Error() != "没有这场评审记录" {
			t.Fatalf("%s：应当 404「没有这场评审记录」（不泄露存在性）：%v", name, err)
		}
	}
}

// 读库出错不能伪装成「没有这场记录」（用户会以为记录丢了），也不能把底层原因给用户看。
func TestDetailByRun_读库出错_按500_不带底层原因(t *testing.T) {
	e := newEnv(t, allPass)
	submit(t, e, job(7, cleanPlan))
	e.store.byIDErr = errors.New("pg: 连接断了 host=10.0.0.5 password=hunter2")

	_, err := e.svc.DetailByRun(context.Background(), wsID, 9001)
	var be *httpx.BizError
	if !errors.As(err, &be) || be.Code != errcode.Internal {
		t.Fatalf("读库出错应当按内部错误处理，不能说成没有记录：%v", err)
	}
	for _, leak := range []string{"pg:", "10.0.0.5", "hunter2"} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("底层原因不该进错误文案：%v", err)
		}
	}
}
