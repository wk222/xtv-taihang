//go:build integration

// 评审会记录的真库测试：唯一键、写入只认进行中、重开、按工作区隔离、闸门找「评审过的提示词」。
// 这些是约束与 SQL 层面的承诺，mock 证明不了。
package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/li904338203/tabtv/backend/internal/council/domain"
	"github.com/li904338203/tabtv/backend/internal/council/repo"
	"github.com/li904338203/tabtv/backend/internal/platform/testsupport"
)

const (
	ws      = int64(8001)
	otherWs = int64(8002)
)

type env struct {
	t    *testing.T
	ctx  context.Context
	repo *repo.Repo
	seq  int64
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testsupport.Fresh(t)
	return &env{t: t, ctx: context.Background(), repo: repo.New(pool)}
}

func (e *env) next() int64 { e.seq++; return 100 + e.seq }

func (e *env) begin(workspace, gen int64, input string) domain.Run {
	e.t.Helper()
	run, created, err := e.repo.Begin(e.ctx, domain.Run{
		ID: e.next(), WorkspaceID: workspace, GenerationID: gen, Version: domain.Version,
		Config: domain.NewConfig("text-a", 3, "编剧,导演", 2, "enforce"), Input: input,
	})
	if err != nil || !created {
		e.t.Fatalf("建记录失败：created=%v err=%v", created, err)
	}
	return run
}

// finish 把一场会写成开完的状态。
func (e *env) finish(run domain.Run, verdict, final string, at time.Time) domain.Run {
	e.t.Helper()
	run.Status, run.Verdict, run.FinalText, run.FinalHash = domain.StatusDone, verdict, final, domain.PlanHash(final)
	run.FinishedAt = &at
	if err := e.repo.Save(e.ctx, &run); err != nil {
		e.t.Fatalf("写开完的记录失败：%v", err)
	}
	return run
}

func TestBegin_一个任务只有一行_重复开会取回同一行(t *testing.T) {
	e := newEnv(t)
	first := e.begin(ws, 1, "方案甲")

	again, created, err := e.repo.Begin(e.ctx, domain.Run{
		ID: e.next(), WorkspaceID: ws, GenerationID: 1, Version: domain.Version,
		Config: domain.NewConfig("text-b", 1, "导演", 1, "off"), Input: "方案乙",
	})
	if err != nil || created {
		t.Fatalf("同一个任务再开应当取回原记录（created=false）：%v %v", created, err)
	}
	if again.ID != first.ID || again.Input != "方案甲" || again.Config.Model != "text-a" {
		t.Fatalf("取回的应是第一次的记录，不被后来的覆盖：%+v", again)
	}
}

func TestBegin_字段完整往返(t *testing.T) {
	e := newEnv(t)
	run := e.begin(ws, 1, "输入原文\n第二行")
	got, err := e.repo.ByGeneration(e.ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != run.ID || got.WorkspaceID != ws || got.GenerationID != 1 || got.Status != domain.StatusRunning ||
		got.Verdict != "" || got.Version != domain.Version || got.Input != "输入原文\n第二行" ||
		got.FinalText != "输入原文\n第二行" || got.FinishedAt != nil {
		t.Fatalf("新记录字段不对：%+v", got)
	}
	if got.Config.Model != "text-a" || got.Config.Rounds != 3 || len(got.Config.Critics) != 2 ||
		got.Config.MaxParallel != 2 || got.Config.LintMode != "enforce" {
		t.Fatalf("配置没有原样存下：%+v", got.Config)
	}
	if got.Rounds == nil || len(got.Rounds) != 0 || got.Lint.Errors == nil || got.Lint.Warnings == nil {
		t.Fatalf("没有内容的数组应当是空数组而不是 nil（接口输出 []）：%+v", got)
	}
}

func TestSave_每一轮的内容原样往返(t *testing.T) {
	e := newEnv(t)
	run := e.begin(ws, 1, "输入")
	start := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	end := start.Add(time.Minute)
	run.Rounds = []domain.Round{{
		Index: 1, PlanIn: "输入", PlanHash: domain.PlanHash("输入"),
		Lint:     domain.LintReport{Errors: []domain.LintIssue{{Code: "no_subtitle", Message: "缺无字幕声明"}}, Warnings: []domain.LintIssue{}},
		Opinions: []domain.Opinion{{Role: "编剧", Passed: false, Issues: []string{"镜头太平"}, Suggestions: []string{"加推近"}, PlanHash: domain.PlanHash("输入")}},
		Revision: &domain.Revision{Text: "修改稿", Unreviewed: true}, StartedAt: start, FinishedAt: &end,
	}}
	run.FinalText = "修改稿"
	if err := e.repo.Save(e.ctx, &run); err != nil {
		t.Fatal(err)
	}
	got, err := e.repo.ByGeneration(e.ctx, 1)
	if err != nil || len(got.Rounds) != 1 {
		t.Fatalf("应当读回一轮：%v %+v", err, got.Rounds)
	}
	r := got.Rounds[0]
	if r.Index != 1 || r.PlanIn != "输入" || len(r.Lint.Errors) != 1 || r.Lint.Errors[0].Code != "no_subtitle" ||
		len(r.Opinions) != 1 || r.Opinions[0].Role != "编剧" || r.Opinions[0].Issues[0] != "镜头太平" ||
		r.Revision == nil || r.Revision.Text != "修改稿" || !r.Revision.Unreviewed ||
		r.FinishedAt == nil || !r.FinishedAt.Equal(end) || !r.Done() {
		t.Fatalf("一轮的内容没有原样存下：%+v", r)
	}
	if got.FinalText != "修改稿" || got.Status != domain.StatusRunning {
		t.Fatalf("定稿与状态不对：%+v", got)
	}
}

func TestSave_只认进行中的记录_迟到的写入作废(t *testing.T) {
	e := newEnv(t)
	run := e.begin(ws, 1, "输入")

	// 先把这场会判成失败（比如任务超时被取消）。
	failed := run
	at := time.Now()
	failed.Status, failed.Error, failed.FinishedAt = domain.StatusFailed, "超时", &at
	if err := e.repo.Save(e.ctx, &failed); err != nil {
		t.Fatal(err)
	}

	// 迟到的引擎又想把它写成 done：必须被拒，不能盖掉已经落定的失败。
	late := run
	late.Status, late.Verdict, late.FinalText = domain.StatusDone, domain.VerdictReady, "迟到的定稿"
	if err := e.repo.Save(e.ctx, &late); !errors.Is(err, repo.ErrNotRunning) {
		t.Fatalf("迟到的写入应当 ErrNotRunning：%v", err)
	}
	got, _ := e.repo.ByGeneration(e.ctx, 1)
	if got.Status != domain.StatusFailed || got.Error != "超时" || got.FinalText == "迟到的定稿" {
		t.Fatalf("已经落定的失败不该被盖掉：%+v", got)
	}
}

func TestReopen_失败或取消的会可以重开_开完的不动(t *testing.T) {
	e := newEnv(t)
	run := e.begin(ws, 1, "输入")
	at := time.Now()
	run.Status, run.Error, run.FinishedAt = domain.StatusFailed, "上游不可用", &at
	if err := e.repo.Save(e.ctx, &run); err != nil {
		t.Fatal(err)
	}

	ok, err := e.repo.Reopen(e.ctx, run.ID)
	if err != nil || !ok {
		t.Fatalf("失败的会应当能重开：%v %v", ok, err)
	}
	got, _ := e.repo.ByGeneration(e.ctx, 1)
	if got.Status != domain.StatusRunning || got.Error != "" || got.FinishedAt != nil {
		t.Fatalf("重开后应是进行中，错误与结束时间清掉：%+v", got)
	}
	if ok, err := e.repo.Reopen(e.ctx, run.ID); ok || err != nil {
		t.Fatalf("进行中的会不该被「重开」，也不该报错：%v %v", ok, err)
	}

	done := e.begin(ws, 2, "另一场")
	e.finish(done, domain.VerdictReady, "定稿内容足够长的一段文字甲乙丙丁", time.Now())
	// 不能只看返回 false：库里的约束（开完必有结论）也会拦住，那是报错而不是「没动」。
	if ok, err := e.repo.Reopen(e.ctx, done.ID); ok || err != nil {
		t.Fatalf("开完的会不能重开，且应当是「没有符合条件的记录」而不是报错：%v %v", ok, err)
	}
	if got, _ := e.repo.ByGeneration(e.ctx, 2); got.Status != domain.StatusDone || got.Verdict != domain.VerdictReady {
		t.Fatalf("开完的会不该被改动：%+v", got)
	}
}

func TestInWorkspace_别的工作区看不到(t *testing.T) {
	e := newEnv(t)
	e.begin(ws, 1, "输入")
	if _, err := e.repo.ByGenerationInWorkspace(e.ctx, ws, 1); err != nil {
		t.Fatalf("本工作区应当取得到：%v", err)
	}
	if _, err := e.repo.ByGenerationInWorkspace(e.ctx, otherWs, 1); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("别的工作区应当 ErrNotFound（不泄露存在性）：%v", err)
	}
	if _, err := e.repo.ByGeneration(e.ctx, 999); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("不存在的任务应当 ErrNotFound：%v", err)
	}
}

// 审批卡上闸门记着的是评审记录号，不是评审会任务的号：按记录号取，同样要按工作区隔离。
func TestByIDInWorkspace_按记录号取_别的工作区与不存在都是找不到(t *testing.T) {
	e := newEnv(t)
	mine := e.begin(ws, 1, "我的方案")
	e.begin(otherWs, 2, "别人的方案")

	got, err := e.repo.ByIDInWorkspace(e.ctx, ws, mine.ID)
	if err != nil || got.ID != mine.ID || got.GenerationID != 1 || got.Input != "我的方案" {
		t.Fatalf("本工作区按记录号应当取得到：%+v %v", got, err)
	}
	if _, err := e.repo.ByIDInWorkspace(e.ctx, otherWs, mine.ID); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("别的工作区按记录号取应当 ErrNotFound（不泄露存在性）：%v", err)
	}
	if _, err := e.repo.ByIDInWorkspace(e.ctx, ws, 999999); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("不存在的记录号应当 ErrNotFound：%v", err)
	}
	// 记录号不是任务号：拿任务号（这里是 1）去取，不能取到 —— 按错了列查会在这里露馅。
	if _, err := e.repo.ByIDInWorkspace(e.ctx, ws, 1); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("任务号 1 不是记录号，不该取到：%v", err)
	}
}

// 准备阶段就被拒的会（note=not_started）：库里存得下、读得回，且不是「开完」（没有结论），
// 也不会被「闸门找评审过的提示词」当成评审过。
func TestNotStarted_失败记录往返_不会被当成评审过(t *testing.T) {
	e := newEnv(t)
	run := e.begin(ws, 1, "")
	at := time.Now()
	run.Status, run.Note, run.Error, run.FinishedAt = domain.StatusFailed, domain.NoteNotStarted, "没有可评审的文字", &at
	if err := e.repo.Save(e.ctx, &run); err != nil {
		t.Fatal(err)
	}
	got, err := e.repo.ByGeneration(e.ctx, 1)
	if err != nil || got.Status != domain.StatusFailed || got.Note != domain.NoteNotStarted ||
		got.Error != "没有可评审的文字" || got.Verdict != "" || len(got.Rounds) != 0 || got.FinishedAt == nil {
		t.Fatalf("没开成的记录应当原样读回：%+v %v", got, err)
	}
	if _, err := e.repo.FindReviewed(e.ctx, ws, "没有可评审的文字，随便一段足够长的提示词内容"); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("没开成的会不算评审过：%v", err)
	}
}

func TestConstraint_开完必有结论_有结论必是开完(t *testing.T) {
	e := newEnv(t)
	run := e.begin(ws, 1, "输入")
	// 越过仓储直接写，证明是库里的约束在把关，而不只是代码自觉。
	pool := testsupport.Pool(t)
	if _, err := pool.Exec(e.ctx, `update council_run set status = 'done' where id = $1`, run.ID); err == nil {
		t.Fatal("done 没有结论应当被约束拒绝")
	}
	if _, err := pool.Exec(e.ctx, `update council_run set verdict = 'READY' where id = $1`, run.ID); err == nil {
		t.Fatal("进行中却有结论应当被约束拒绝")
	}
	if _, err := pool.Exec(e.ctx, `update council_run set status = 'done', verdict = 'MAYBE' where id = $1`, run.ID); err == nil {
		t.Fatal("结论只能是 READY / BLOCKED")
	}
	if _, err := pool.Exec(e.ctx, `update council_run set status = 'paused' where id = $1`, run.ID); err == nil {
		t.Fatal("状态只能是四种之一")
	}
}

// ---------------------------------------------------------------- 闸门问「这段提示词评审过吗」

const (
	finalA = "无字幕。一只黑色太行犬四脚着地站在院子里，镜头缓慢推近。结尾再次声明：无字幕。"
	finalB = "无字幕。四条狗并排蹲在卫生室门口，镜头缓慢拉远。结尾再次声明：无字幕。"
)

func TestFindReviewed_整段定稿出现在提示词里才算(t *testing.T) {
	e := newEnv(t)
	e.finish(e.begin(ws, 1, "输入"), domain.VerdictReady, finalA, time.Now())

	prompt := "镜头一：" + finalA + "\n节点自己的补充：竖屏 9:16"
	got, err := e.repo.FindReviewed(e.ctx, ws, prompt)
	if err != nil || got.Verdict != domain.VerdictReady || got.FinalText != finalA {
		t.Fatalf("定稿整段出现在提示词里应当找到：%v %+v", err, got)
	}
	// 只出现了定稿的一部分：不算评审过（改过一个字也就不是评审的那一份了）。
	if _, err := e.repo.FindReviewed(e.ctx, ws, strings.Replace(prompt, "缓慢推近", "快速推近", 1)); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("定稿被改过就不算评审过：%v", err)
	}
	if _, err := e.repo.FindReviewed(e.ctx, ws, "完全不相干的另一段提示词"); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("没出现不算：%v", err)
	}
}

func TestFindReviewed_按工作区隔离(t *testing.T) {
	e := newEnv(t)
	e.finish(e.begin(ws, 1, "输入"), domain.VerdictReady, finalA, time.Now())
	if _, err := e.repo.FindReviewed(e.ctx, otherWs, finalA); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("别的工作区评审过的不算：%v", err)
	}
}

func TestFindReviewed_进行中失败的不算(t *testing.T) {
	e := newEnv(t)
	e.begin(ws, 1, finalA) // 进行中：final_text 一开始就是输入原文，不能因此被当成评审过
	failed := e.begin(ws, 2, finalB)
	at := time.Now()
	failed.Status, failed.Error, failed.FinishedAt = domain.StatusFailed, "超时", &at
	if err := e.repo.Save(e.ctx, &failed); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{finalA, finalB} {
		if _, err := e.repo.FindReviewed(e.ctx, ws, p); !errors.Is(err, repo.ErrNotFound) {
			t.Fatalf("没开完的会不算评审过（%q）：%v", p, err)
		}
	}
}

func TestFindReviewed_太短的定稿不算(t *testing.T) {
	e := newEnv(t)
	short := "无字幕。" // 4 个字：会碰巧出现在任何提示词里
	e.finish(e.begin(ws, 1, short), domain.VerdictReady, short, time.Now())
	if _, err := e.repo.FindReviewed(e.ctx, ws, "随便一段提示词。无字幕。更多内容。"); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("定稿短于 %d 个字不算：%v", repo.MinReviewedRunes, err)
	}
	// 恰好 12 个字（按字数，不是字节数）算数。
	twelve := "一二三四五六七八九十一二"
	e.finish(e.begin(ws, 2, twelve), domain.VerdictReady, twelve, time.Now())
	if _, err := e.repo.FindReviewed(e.ctx, ws, "前文"+twelve+"后文"); err != nil {
		t.Fatalf("刚好 %d 个字应当算：%v", repo.MinReviewedRunes, err)
	}
}

func TestFindReviewed_有通过的取通过的_否则取最近的(t *testing.T) {
	e := newEnv(t)
	// 同一段定稿被两场会产出：较早的 READY、较新的 BLOCKED，提示词里两份都有。
	old := time.Now().Add(-time.Hour)
	ready := e.finish(e.begin(ws, 1, "输入甲"), domain.VerdictReady, finalA, old)
	e.finish(e.begin(ws, 2, "输入乙"), domain.VerdictBlocked, finalA, time.Now())

	got, err := e.repo.FindReviewed(e.ctx, ws, finalA)
	if err != nil || got.ID != ready.ID || got.Verdict != domain.VerdictReady {
		t.Fatalf("有通过的就取通过的（哪怕更早）：%v %+v", err, got)
	}

	// 只有不通过的两场：取最近的。
	e2 := newEnv(t)
	e2.finish(e2.begin(ws, 1, "输入甲"), domain.VerdictBlocked, finalB, old)
	newer := e2.finish(e2.begin(ws, 2, "输入乙"), domain.VerdictBlocked, finalB, time.Now())
	got, err = e2.repo.FindReviewed(e2.ctx, ws, finalB)
	if err != nil || got.ID != newer.ID {
		t.Fatalf("都不通过就取最近的：%v %+v", err, got)
	}
}

// ---------------------------------------------------------------- 孤儿扫描用的「久没动静」查询

// age 把一场会的 updated_at 拨到 d 之前（越过仓储直接写库：测试里不真的等）。
func (e *env) age(gen int64, d time.Duration) {
	e.t.Helper()
	if _, err := testsupport.Pool(e.t).Exec(e.ctx,
		`update council_run set updated_at = now() - make_interval(secs => $2) where generation_id = $1`,
		gen, d.Seconds()); err != nil {
		e.t.Fatal(err)
	}
}

func ids(list []domain.Run) []int64 {
	out := make([]int64, 0, len(list))
	for _, r := range list {
		out = append(out, r.ID)
	}
	return out
}

func TestStale_只取进行中且久没写过的_最久的在前(t *testing.T) {
	e := newEnv(t)
	newer := e.begin(ws, 1, "较久没动")
	e.age(1, 10*time.Minute)
	oldest := e.begin(ws, 2, "最久没动")
	e.age(2, 3*time.Hour)
	e.begin(ws, 3, "刚写过") // 不够久
	e.age(3, 30*time.Second)

	failed := e.begin(ws, 4, "已失败") // 够久，但不是进行中
	at := time.Now()
	failed.Status, failed.Error, failed.FinishedAt = domain.StatusFailed, "超时", &at
	if err := e.repo.Save(e.ctx, &failed); err != nil {
		t.Fatal(err)
	}
	e.age(4, time.Hour)
	e.finish(e.begin(ws, 5, "开完了"), domain.VerdictReady, finalA, time.Now())
	e.age(5, time.Hour)

	got, err := e.repo.Stale(e.ctx, 2*time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{oldest.ID, newer.ID}; len(got) != 2 || got[0].ID != want[0] || got[1].ID != want[1] {
		t.Fatalf("应只取进行中且超过 2 分钟没写过的，最久的在前：want %v got %v", want, ids(got))
	}
	if got[0].Rounds == nil || got[0].Config.Model != "text-a" || got[0].GenerationID != 2 {
		t.Fatalf("取回的应是完整记录（收尾要原样写回它的轮次）：%+v", got[0])
	}

	one, err := e.repo.Stale(e.ctx, 2*time.Minute, 1)
	if err != nil || len(one) != 1 || one[0].ID != oldest.ID {
		t.Fatalf("limit 应当生效且保留最久的那条：%v %v", err, ids(one))
	}
	none, err := e.repo.Stale(e.ctx, 24*time.Hour, 10)
	if err != nil || len(none) != 0 {
		t.Fatalf("门槛比谁都长就没有：%v %v", err, ids(none))
	}
}

// 开着的会每走一步都 Save，Save 必须刷新 updated_at：这是「久没写 = 开会的那一边没了」这个判断的根基。
func TestStale_每次写入都刷新时间_开着的会不会被当成孤儿(t *testing.T) {
	e := newEnv(t)
	run := e.begin(ws, 1, "输入")
	e.age(1, time.Hour)
	if got, _ := e.repo.Stale(e.ctx, 2*time.Minute, 10); len(got) != 1 {
		t.Fatalf("前提：一小时没写的进行中记录应当被查到：%v", ids(got))
	}

	run.FinalText = "进行了一步"
	if err := e.repo.Save(e.ctx, &run); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.repo.Stale(e.ctx, 2*time.Minute, 10); len(got) != 0 {
		t.Fatalf("刚写过一次就不该再被当成久没动静：%v", ids(got))
	}
}
