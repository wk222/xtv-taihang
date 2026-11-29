package app_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/li904338203/tabtv/backend/internal/council/app"
	"github.com/li904338203/tabtv/backend/internal/council/domain"
	gendomain "github.com/li904338203/tabtv/backend/internal/generation/domain"
)

// 孤儿收尾（Sweep）：评审记录还挂着「进行中」、任务却已经结束。
// 判孤儿要两个条件同时成立（记录久没写 + 任务已失败 / 取消 / 不存在），下面每个反例都在钉其中一条。

// seedRunning 直接在记录库里放一场进行中的会：开完了 rounds 轮，上次写入在 idle 之前。
func seedRunning(t *testing.T, e *env, id, gen int64, rounds int, idle time.Duration) {
	t.Helper()
	run := domain.Run{
		ID: id, WorkspaceID: wsID, GenerationID: gen, Status: domain.StatusRunning, Version: domain.Version,
		Config: domain.NewConfig("text-a", 3, "编剧,导演", 2, domain.LintEnforce),
		Input:  cleanPlan, FinalText: cleanPlan, Rounds: []domain.Round{},
	}
	done := time.Now()
	for i := 1; i <= rounds; i++ {
		run.Rounds = append(run.Rounds, domain.Round{Index: i, PlanIn: cleanPlan, FinishedAt: &done})
	}
	if _, created, err := e.store.Begin(context.Background(), run); err != nil || !created {
		t.Fatalf("放进评审记录失败：created=%v err=%v", created, err)
	}
	e.store.age(gen, idle)
}

func sweep(t *testing.T, e *env) int {
	t.Helper()
	n, err := e.svc.Sweep(context.Background())
	if err != nil {
		t.Fatalf("Sweep 不应出错：%v", err)
	}
	return n
}

func TestSweep_任务已失败的孤儿收尾成失败(t *testing.T) {
	e := newEnv(t, allPass)
	seedRunning(t, e, 1, 11, 2, 10*time.Minute)
	e.gens.setGen(11, gendomain.StatusFailed)

	if n := sweep(t, e); n != 1 {
		t.Fatalf("应收尾 1 场，实际 %d", n)
	}
	run := e.store.get(11)
	if run.Status != domain.StatusFailed || run.FinishedAt == nil || !strings.Contains(run.Error, "已开完 2 轮") {
		t.Fatalf("应收尾成失败并说清已开完几轮：%+v", run)
	}
	if len(run.Rounds) != 2 {
		t.Fatalf("已开完的轮次要留着（同一个任务重试时接着开）：%d", len(run.Rounds))
	}
	if n := sweep(t, e); n != 0 {
		t.Fatalf("收尾过的不该再被收尾，实际 %d", n)
	}
}

func TestSweep_任务已取消的孤儿收尾成已取消(t *testing.T) {
	e := newEnv(t, allPass)
	seedRunning(t, e, 1, 12, 1, 10*time.Minute)
	e.gens.setGen(12, gendomain.StatusCancelled)

	if n := sweep(t, e); n != 1 {
		t.Fatalf("应收尾 1 场，实际 %d", n)
	}
	if run := e.store.get(12); run.Status != domain.StatusCancelled || !strings.Contains(run.Error, "已取消") {
		t.Fatalf("应收尾成已取消：%+v", run)
	}
}

func TestSweep_任务已不存在也收尾(t *testing.T) {
	e := newEnv(t, allPass)
	seedRunning(t, e, 1, 13, 0, 10*time.Minute)
	e.gens.failInfo(13, app.ErrGenerationGone)

	if n := sweep(t, e); n != 1 {
		t.Fatalf("应收尾 1 场，实际 %d", n)
	}
	if run := e.store.get(13); run.Status != domain.StatusFailed || !strings.Contains(run.Error, "已不存在") {
		t.Fatalf("任务没了应收尾成失败：%+v", run)
	}
}

// 任务还在排队 / 进行 / 等批准（以及不可能出现的已成功）：那是正在开的会，或马上要接着开的会，一概不碰。
func TestSweep_任务还没结束的不碰(t *testing.T) {
	e := newEnv(t, allPass)
	live := []string{gendomain.StatusQueued, gendomain.StatusRunning, gendomain.StatusAwaitingApproval, gendomain.StatusSuccess}
	for i, st := range live {
		gen := int64(20 + i)
		seedRunning(t, e, int64(100+i), gen, 1, time.Hour)
		e.gens.setGen(gen, st)
	}
	if n := sweep(t, e); n != 0 {
		t.Fatalf("任务没结束的会不该被收尾，实际收尾 %d 场", n)
	}
	for i, st := range live {
		if run := e.store.get(int64(20 + i)); run.Status != domain.StatusRunning {
			t.Errorf("任务状态 %s 的会被动了：%+v", st, run)
		}
	}
}

// 任务失败了但记录刚写过：开会的那一边可能还在收尾，别抢。
func TestSweep_刚写过的不碰(t *testing.T) {
	e := newEnv(t, allPass)
	seedRunning(t, e, 1, 31, 1, 20*time.Second)
	e.gens.setGen(31, gendomain.StatusFailed)

	if n := sweep(t, e); n != 0 {
		t.Fatalf("刚写过的记录不该被收尾，实际 %d", n)
	}
	if run := e.store.get(31); run.Status != domain.StatusRunning {
		t.Fatalf("记录被动了：%+v", run)
	}
}

// 读不到某个任务的状态时：这一场留到下一轮，其余照常收尾，错误带着记录号报出来。
func TestSweep_单场出错不连累其余(t *testing.T) {
	e := newEnv(t, allPass)
	seedRunning(t, e, 41, 41, 1, 10*time.Minute) // 读任务会失败
	seedRunning(t, e, 42, 42, 1, 9*time.Minute)  // 正常的孤儿
	e.gens.failInfo(41, errors.New("库连不上"))
	e.gens.setGen(42, gendomain.StatusFailed)

	n, err := e.svc.Sweep(context.Background())
	if n != 1 || err == nil || !strings.Contains(err.Error(), "评审记录 41") {
		t.Fatalf("应收尾 1 场，并报出 41 号的错误：n=%d err=%v", n, err)
	}
	if e.store.get(41).Status != domain.StatusRunning || e.store.get(42).Status != domain.StatusFailed {
		t.Fatal("读不到状态的那场应原样留着，另一场应已收尾")
	}
}

func TestSweep_读不出久没动静的记录_报错(t *testing.T) {
	e := newEnv(t, allPass)
	e.store.staleErr = errors.New("库连不上")
	if n, err := e.svc.Sweep(context.Background()); n != 0 || err == nil {
		t.Fatalf("应当报错且没有收尾：n=%d err=%v", n, err)
	}
}

// racingStore 在「读到孤儿」与「写回终态」之间，让另一边把会开完 —— 迟到的收尾不能把结论盖掉。
type racingStore struct{ *memStore }

func (r racingStore) Stale(ctx context.Context, idle time.Duration, limit int) ([]domain.Run, error) {
	list, err := r.memStore.Stale(ctx, idle, limit)
	r.mu.Lock()
	for g, run := range r.runs {
		run.Status, run.Verdict = domain.StatusDone, domain.VerdictReady
		r.runs[g] = run
	}
	r.mu.Unlock()
	return list, err
}

func TestSweep_收尾时会已被别处开完_不覆盖也不算(t *testing.T) {
	e := newEnv(t, allPass)
	seedRunning(t, e, 1, 51, 1, 10*time.Minute)
	e.gens.setGen(51, gendomain.StatusFailed)
	svc := app.New(racingStore{e.store}, e.gens, e.models, e.st, e.speaker, func() int64 { return 9001 },
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	n, err := svc.Sweep(context.Background())
	if n != 0 || err != nil {
		t.Fatalf("别处已经定了结论：不算收尾、也不是错误：n=%d err=%v", n, err)
	}
	if run := e.store.get(51); run.Status != domain.StatusDone || run.Verdict != domain.VerdictReady {
		t.Fatalf("已开完的结论被盖掉了：%+v", run)
	}
}

// 收尾不堵路：孤儿被收尾成失败后，同一个任务被重新跑起来（执行器重试 / 恢复扫描放回队列）时，
// 能接着已开完的轮次往下开，而不是卡在「记录已结束」。
func TestSweep_收尾之后同一个任务仍能续开(t *testing.T) {
	e := newEnv(t, allPass)
	seedRunning(t, e, 9001, 61, 1, 10*time.Minute)
	e.gens.setGen(61, gendomain.StatusFailed)
	if n := sweep(t, e); n != 1 {
		t.Fatalf("应收尾 1 场，实际 %d", n)
	}

	e.gens.setGen(61, gendomain.StatusRunning) // 任务被放回队列重新领到
	res := submit(t, e, job(61, cleanPlan))
	if res.Outcome != gendomain.SubmitCompleted {
		t.Fatalf("收尾过的会应当能续开并完成：%+v", res)
	}
	if run := e.store.get(61); run.Status != domain.StatusDone || run.Error != "" || run.FinishedAt == nil {
		t.Fatalf("续开完应是 done，且不留旧错误：%+v", run)
	}
}
