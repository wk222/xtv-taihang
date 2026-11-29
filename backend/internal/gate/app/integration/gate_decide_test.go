//go:build integration

package integration

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gateapp "github.com/li904338203/tabtv/backend/internal/gate/app"
	gaterepo "github.com/li904338203/tabtv/backend/internal/gate/repo"
	gendomain "github.com/li904338203/tabtv/backend/internal/generation/domain"
	"github.com/li904338203/tabtv/backend/internal/platform/settings"
	"github.com/li904338203/tabtv/backend/internal/transport/errcode"
)

// 批准一次：任务变 queued、outbox 一条、决定与放行项落库，账本里能看到这一笔。
func TestApprove_基本流程与账本(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("要批准的内容", "k-1")
	v, err := e.approve(id)
	if err != nil {
		t.Fatal(err)
	}
	if v.Decision != "approved" || v.GenerationStatus != gendomain.StatusQueued || v.DecidedAt == nil {
		t.Fatalf("批准后的视图不对：%+v", v)
	}
	if e.decision(id) != "approved" {
		t.Fatal("决定应落库")
	}
	rows, _, sum, err := e.gate.Ledger(e.ctx, ws, 50, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].GenerationID != id || rows[0].EstFen != estFen {
		t.Fatalf("账本应有这一笔：%+v", rows)
	}
	if sum.TodayApprovedCount != 1 || sum.TodayApprovedFen != estFen || sum.PendingCount != 0 {
		t.Fatalf("汇总不对：%+v", sum)
	}
	// 批准后不能再批准，也不能再驳回。
	if _, err := e.approve(id); bizCode(err) != errcode.InvalidStateTransition {
		t.Errorf("重复批准应 409(状态不允许)，实际：%v", err)
	}
	if _, err := e.gate.Reject(e.ctx, ws, id, user, ""); bizCode(err) != errcode.InvalidStateTransition {
		t.Errorf("批准后驳回应 409，实际：%v", err)
	}
}

// 批准的必须是给人看的那一份：哈希不对一律拒绝；不认识的放行项也拒绝。
func TestApprove_哈希不符与未知放行项(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("内容", "k-1")
	_, err := e.gate.Approve(e.ctx, gateapp.ApproveInput{
		WorkspaceID: ws, GenerationID: id, UserID: user, ContentHash: "0000",
	})
	if bizCode(err) != errcode.VersionConflict {
		t.Errorf("哈希不符应 409(版本冲突)，实际：%v", err)
	}
	d, _, _ := e.gate.Detail(e.ctx, ws, id)
	_, err = e.gate.Approve(e.ctx, gateapp.ApproveInput{
		WorkspaceID: ws, GenerationID: id, UserID: user, ContentHash: d.ContentHash, Overrides: []string{"lnit"},
	})
	if bizCode(err) != errcode.InvalidArgument {
		t.Errorf("不认识的放行项应 400，实际：%v", err)
	}
	if e.status(id) != gendomain.StatusAwaitingApproval {
		t.Error("被拒的批准不该改变任务状态")
	}
}

// 别的工作区批不了、驳不了、看不到。
func TestApprove_工作区隔离(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("内容", "k-1")
	d, _, _ := e.gate.Detail(e.ctx, ws, id)
	if _, err := e.gate.Approve(e.ctx, gateapp.ApproveInput{
		WorkspaceID: ws + 1, GenerationID: id, UserID: user, ContentHash: d.ContentHash,
	}); bizCode(err) != errcode.NotFound {
		t.Errorf("别的工作区批准应 404，实际：%v", err)
	}
	if _, err := e.gate.Reject(e.ctx, ws+1, id, user, ""); bizCode(err) != errcode.NotFound {
		t.Errorf("别的工作区驳回应 404，实际：%v", err)
	}
	if _, _, err := e.gate.Detail(e.ctx, ws+1, id); bizCode(err) != errcode.NotFound {
		t.Errorf("别的工作区看详情应 404，实际：%v", err)
	}
}

// I5：机检有错误必须明确放行（lint），带了才批准，并记在决定里。
func TestApprove_I5_机检有错误必须放行(t *testing.T) {
	e := newEnv(t)
	e.gate.SetLinter(fakeLinter{errs: 2})
	id := e.mustAccept("缺少不要字幕声明的内容", "k-1")

	d, _, _ := e.gate.Detail(e.ctx, ws, id)
	if len(d.RequiredOverrides) != 1 || d.RequiredOverrides[0] != "lint" {
		t.Fatalf("详情应标出需要放行 lint：%+v", d.RequiredOverrides)
	}
	_, err := e.approve(id)
	if bizCode(err) != errcode.GateOverrideRequired {
		t.Fatalf("不带放行项应 422(GATE_OVERRIDE_REQUIRED)，实际：%v", err)
	}
	if missing, _ := bizDetails(err)["missing"].([]string); len(missing) != 1 || missing[0] != "lint" {
		t.Errorf("details.missing 应列出 lint，实际 %v", bizDetails(err))
	}
	if e.status(id) != gendomain.StatusAwaitingApproval || e.outbox(id) != 0 {
		t.Fatal("被拒的批准不该放行任务")
	}

	v, err := e.approve(id, "lint")
	if err != nil {
		t.Fatalf("带了放行项应批准：%v", err)
	}
	if len(v.Overrides) != 1 || v.Overrides[0] != "lint" {
		t.Errorf("放行项应记在决定里：%+v", v.Overrides)
	}
}

// I5：策略要求评审会而没有评审结论，同样必须放行（council）。
func TestApprove_I5_要求评审会而没过必须放行(t *testing.T) {
	e := newEnv(t)
	e.setPolicy(nil, true)
	id := e.mustAccept("要求评审会的内容", "k-1")
	if _, err := e.approve(id); bizCode(err) != errcode.GateOverrideRequired {
		t.Fatalf("应要求放行 council，实际：%v", err)
	}
	if _, err := e.approve(id, "council"); err != nil {
		t.Fatalf("带了 council 应批准：%v", err)
	}
}

// 评审会接入：策略要求评审、而这段提示词被评审会评过且通过 —— 不需要再放行 council，结论写进记录。
func TestApprove_评审通过则免放行_结论写进记录(t *testing.T) {
	e := newEnv(t)
	c := &fakeCouncil{runID: 77, verdict: "READY"}
	e.gate.SetCouncil(c)
	e.setPolicy(nil, true)
	id := e.mustAccept("评审过的内容", "k-1")

	d, _, err := e.gate.Detail(e.ctx, ws, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.CouncilRunID != 77 || d.CouncilVerdict != "READY" {
		t.Fatalf("评审结论应写进记录：run=%d verdict=%q", d.CouncilRunID, d.CouncilVerdict)
	}
	if len(d.RequiredOverrides) != 0 {
		t.Fatalf("评审通过就不该再要求放行 council：%v", d.RequiredOverrides)
	}
	if c.lastWS != ws || !strings.Contains(c.lastPrompt, "评审过的内容") || !strings.Contains(c.lastPrompt, "四只狗并排坐着") {
		t.Fatalf("应当拿生效提示词（上游文本 + 节点提示词）问评审会：ws=%d prompt=%q", c.lastWS, c.lastPrompt)
	}
	if _, err := e.approve(id); err != nil {
		t.Fatalf("评审通过的不带放行项应能批准：%v", err)
	}
}

// 评审会给了 BLOCKED：策略要求评审时，批准必须明确放行 council；放行项记在决定里。
func TestApprove_评审没通过必须放行council(t *testing.T) {
	e := newEnv(t)
	e.gate.SetCouncil(&fakeCouncil{runID: 78, verdict: "BLOCKED"})
	e.setPolicy(nil, true)
	id := e.mustAccept("评审没通过的内容", "k-1")

	d, _, _ := e.gate.Detail(e.ctx, ws, id)
	if d.CouncilVerdict != "BLOCKED" || len(d.RequiredOverrides) != 1 || d.RequiredOverrides[0] != "council" {
		t.Fatalf("应记下 BLOCKED 并要求放行 council：%q %v", d.CouncilVerdict, d.RequiredOverrides)
	}
	if _, err := e.approve(id); bizCode(err) != errcode.GateOverrideRequired {
		t.Fatalf("不带放行项应 422(GATE_OVERRIDE_REQUIRED)，实际：%v", err)
	}
	v, err := e.approve(id, "council")
	if err != nil || len(v.Overrides) != 1 || v.Overrides[0] != "council" {
		t.Fatalf("带了 council 应批准并记下放行项：%v %+v", err, v.Overrides)
	}
}

// 策略没要求评审会时，评审结论照样记下来（审批卡上能看到），但不拦。
func TestApprove_不要求评审时也记下结论_不拦(t *testing.T) {
	e := newEnv(t)
	e.gate.SetCouncil(&fakeCouncil{runID: 79, verdict: "BLOCKED"})
	id := e.mustAccept("内容", "k-1")
	d, _, _ := e.gate.Detail(e.ctx, ws, id)
	if d.CouncilRunID != 79 || d.CouncilVerdict != "BLOCKED" || len(d.RequiredOverrides) != 0 {
		t.Fatalf("结论应记下、不要求放行：%+v", d)
	}
	e.mustApprove(id)
}

// 没评审过（评审会回 0）：记录里不带评审结论；策略要求评审时同样要放行。
func TestApprove_没评审过_不带结论(t *testing.T) {
	e := newEnv(t)
	e.gate.SetCouncil(&fakeCouncil{})
	e.setPolicy(nil, true)
	id := e.mustAccept("没评审过的内容", "k-1")
	d, _, _ := e.gate.Detail(e.ctx, ws, id)
	if d.CouncilRunID != 0 || d.CouncilVerdict != "" || len(d.RequiredOverrides) != 1 || d.RequiredOverrides[0] != "council" {
		t.Fatalf("没评审过：不带结论，要求放行 council：%+v", d)
	}
}

// I6：今日预算 100 分、每条 60 分：第二条批不了，任务留在等待批准。
func TestApprove_I6_超出今日预算被拒(t *testing.T) {
	e := newEnv(t)
	e.st.setInt(settings.GateDailyBudgetYuan, 1) // 1 元 = 100 分
	a := e.mustAccept("预算内的内容", "k-a")
	b := e.mustAccept("超预算的内容", "k-b")
	e.mustApprove(a)
	_, err := e.approve(b)
	if bizCode(err) != errcode.QuotaExceeded {
		t.Fatalf("超预算应 422(超出配额)，实际：%v", err)
	}
	if d := bizDetails(err); d["reason"] != "gate_over_budget" {
		t.Errorf("details.reason 应为 gate_over_budget，实际 %v", d)
	}
	if e.status(b) != gendomain.StatusAwaitingApproval {
		t.Error("超预算被拒后任务应仍在等待批准")
	}
	// 调高预算后能批。
	e.st.setInt(settings.GateDailyBudgetYuan, 10)
	e.mustApprove(b)
}

// I6：两条同时批准，预算只够一条 —— 预算锁让它们串行，恰好一条成功。
func TestApprove_I6_并发批准不绕过预算(t *testing.T) {
	e := newEnv(t)
	e.st.setInt(settings.GateDailyBudgetYuan, 1)
	const n = 6
	ids := make([]int64, n)
	for i := range ids {
		ids[i] = e.mustAccept("并发批准的内容"+string(rune('A'+i)), "k-"+string(rune('a'+i)))
	}

	// 💡 光让 6 个协程一起冲不行：每次批准只有几毫秒，哪怕没有预算锁它们也常常碰巧排成队，测试侥幸通过
	// （实测：把预算锁换成空操作，这个用例连跑 3 次都绿）。
	// 所以先由测试自己占住预算锁，再放 6 个批准进来：真有锁，它们一个都过不去；没有锁，立刻就批完了。
	hold, err := e.pool.Begin(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(e.ctx) }()
	class, key := gaterepo.BudgetLockKeys(ws)
	if _, err := hold.Exec(e.ctx, `select pg_advisory_xact_lock($1::int, $2::int)`, class, key); err != nil {
		t.Fatal(err)
	}

	errs := make([]error, n)
	var done atomic.Int32
	var wg sync.WaitGroup
	wg.Add(n)
	for i := range ids {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = e.approve(ids[i])
			done.Add(1)
		}(i)
	}
	time.Sleep(600 * time.Millisecond)
	if d := done.Load(); d != 0 {
		t.Fatalf("预算锁被占着，批准不该有任何一条走完，实际已走完 %d 条（批准没有先取预算锁？）", d)
	}
	if c := e.count(`select count(*) from gate_record where decision = 'approved'`); c != 0 {
		t.Fatalf("预算锁被占着，不该有已批准的记录，实际 %d 条", c)
	}
	if err := hold.Rollback(e.ctx); err != nil { // 放开预算锁，6 条排队依次进去
		t.Fatal(err)
	}
	wg.Wait()
	ok := 0
	for i, err := range errs {
		switch {
		case err == nil:
			ok++
		case bizCode(err) != errcode.QuotaExceeded:
			t.Fatalf("第 %d 条应成功或超预算，实际：%v", i, err)
		}
	}
	if ok != 1 {
		t.Fatalf("预算只够 1 条，应恰好 1 条批准成功，实际 %d 条", ok)
	}
	if c := e.count(`select count(*) from gate_record where decision = 'approved'`); c != 1 {
		t.Errorf("库里应恰好 1 条已批准，实际 %d", c)
	}
}

// 驳回：先记决定再取消，任务取消、退款；之后既批不了也驳不了；同时批准与驳回只有一方赢。
func TestReject_取消并退款(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("要驳回的内容", "k-1")
	v, err := e.gate.Reject(e.ctx, ws, id, user, "镜头不对")
	if err != nil {
		t.Fatal(err)
	}
	if v.Decision != "rejected" || v.GenerationStatus != gendomain.StatusCancelled || v.Note != "镜头不对" {
		t.Fatalf("驳回后的视图不对：%+v", v)
	}
	if e.balance() != 1000 {
		t.Errorf("驳回应退款，余额应为 1000，实际 %d", e.balance())
	}
	if _, err := e.approve(id); bizCode(err) != errcode.InvalidStateTransition {
		t.Errorf("驳回后批准应 409，实际：%v", err)
	}
	if _, err := e.gate.Reject(e.ctx, ws, id, user, ""); bizCode(err) != errcode.InvalidStateTransition {
		t.Errorf("重复驳回应 409，实际：%v", err)
	}
}

func TestDecide_批准与驳回并发只有一方赢(t *testing.T) {
	for round := 0; round < 5; round++ {
		e := newEnv(t)
		id := e.mustAccept("批准驳回赛跑", "k-1")
		d, _, _ := e.gate.Detail(e.ctx, ws, id)
		var approveErr, rejectErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, approveErr = e.gate.Approve(e.ctx, gateapp.ApproveInput{
				WorkspaceID: ws, GenerationID: id, UserID: user, ContentHash: d.ContentHash})
		}()
		go func() {
			defer wg.Done()
			_, rejectErr = e.gate.Reject(e.ctx, ws, id, user, "")
		}()
		wg.Wait()
		if (approveErr == nil) == (rejectErr == nil) {
			t.Fatalf("第 %d 轮：批准与驳回应恰好一方成功，批准 err=%v，驳回 err=%v", round, approveErr, rejectErr)
		}
		dec := e.decision(id)
		st := e.status(id)
		switch {
		case approveErr == nil && (dec != "approved" || st != gendomain.StatusQueued):
			t.Fatalf("批准赢了，决定应为 approved、任务 queued，实际 %s / %s", dec, st)
		case rejectErr == nil && (dec != "rejected" || st != gendomain.StatusCancelled):
			t.Fatalf("驳回赢了，决定应为 rejected、任务 cancelled，实际 %s / %s", dec, st)
		}
	}
}

// 过期：到期没人决定，扫描记"过期"、取消并退款；之后批准不了。
func TestSweep_到期自动取消并退款(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("没人管的内容", "k-1")
	if _, err := e.pool.Exec(e.ctx,
		`update gate_record set expires_at = now() - interval '1 minute' where generation_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	st, err := e.gate.Sweep(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Expired != 1 {
		t.Fatalf("应过期 1 条，实际 %+v", st)
	}
	if e.decision(id) != "expired" || e.status(id) != gendomain.StatusCancelled {
		t.Fatalf("应记过期并取消，实际 %s / %s", e.decision(id), e.status(id))
	}
	if e.balance() != 1000 {
		t.Errorf("过期应退款，余额应为 1000，实际 %d", e.balance())
	}
	if _, err := e.approve(id); bizCode(err) != errcode.InvalidStateTransition {
		t.Errorf("过期后批准应 409，实际：%v", err)
	}
	// 再扫一轮什么都不会发生（幂等）。
	if st, _ := e.gate.Sweep(e.ctx); st.Expired+st.Repaired+st.Closed != 0 {
		t.Errorf("第二轮扫描应无事可做，实际 %+v", st)
	}
}

// 修复：决定已写下（驳回）但取消没做完（崩在中间）→ 扫描补取消并退款。
func TestSweep_补做没做完的取消(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("崩在中间的驳回", "k-1")
	ok, err := e.gateRepo.Decide(e.ctx, ws, id, "rejected", user, "")
	if err != nil || !ok {
		t.Fatalf("先只写决定：%v %v", ok, err)
	}
	if e.status(id) != gendomain.StatusAwaitingApproval {
		t.Fatal("此刻任务还应停在等待批准（模拟崩在取消之前）")
	}
	st, err := e.gate.Sweep(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Repaired != 1 || e.status(id) != gendomain.StatusCancelled || e.balance() != 1000 {
		t.Fatalf("应补做取消并退款：%+v 状态 %s 余额 %d", st, e.status(id), e.balance())
	}
}

// 收尾：用户在任务列表里直接取消了等待批准的任务（走通用取消，不经过闸门）→ 记录收尾成驳回，不再躺在待批准里。
func TestSweep_被别处取消的记录收尾(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("在任务列表里被取消", "k-1")
	if err := e.svc.Cancel(e.ctx, ws, id, "不要了"); err != nil {
		t.Fatal(err)
	}
	items, _, _ := e.gate.Pending(e.ctx, ws)
	if len(items) != 0 {
		t.Fatalf("已取消的任务不该出现在待批准里，实际 %d 条", len(items))
	}
	st, err := e.gate.Sweep(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Closed != 1 || e.decision(id) != "rejected" {
		t.Fatalf("应收尾成驳回：%+v 决定 %s", st, e.decision(id))
	}
}

// 账本分页：游标按（决定时间，任务 ID）走，不重不漏。
func TestLedger_游标分页(t *testing.T) {
	e := newEnv(t)
	var ids []int64
	for i := 0; i < 5; i++ {
		id := e.mustAccept("账本内容"+string(rune('A'+i)), "k-"+string(rune('a'+i)))
		ids = append(ids, id)
		if i%2 == 0 {
			e.mustApprove(id)
		} else if _, err := e.gate.Reject(e.ctx, ws, id, user, ""); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[int64]bool{}
	cursor := ""
	for page := 0; page < 10; page++ {
		rows, next, _, err := e.gate.Ledger(e.ctx, ws, 2, cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if seen[r.GenerationID] {
				t.Fatalf("第 %d 页出现重复记录 %d", page, r.GenerationID)
			}
			seen[r.GenerationID] = true
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != len(ids) {
		t.Fatalf("5 条应全部翻到，实际 %d 条", len(seen))
	}
}
