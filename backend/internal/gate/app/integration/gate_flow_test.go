//go:build integration

package integration

import (
	"strconv"
	"sync"
	"testing"

	genapp "github.com/li904338203/tabtv/backend/internal/generation/app"
	gendomain "github.com/li904338203/tabtv/backend/internal/generation/domain"
	"github.com/li904338203/tabtv/backend/internal/platform/settings"
	"github.com/li904338203/tabtv/backend/internal/transport/errcode"
)

// 视频受理后进入等待批准：已扣费、没有死线、没有 outbox（Worker 看不见它）、闸门记录与任务同在。
func TestGate_受理后进入等待批准(t *testing.T) {
	e := newEnv(t)
	res, err := e.accept("四只狗并排坐着，镜头缓缓推近", "k-1")
	if err != nil {
		t.Fatal(err)
	}
	g := res.Generation
	if g.Status != gendomain.StatusAwaitingApproval {
		t.Fatalf("应为 awaiting_approval，实际 %s", g.Status)
	}
	if g.DeadlineAt != nil {
		t.Error("等待批准期间不该有死线（死线从批准那一刻起算）")
	}
	if g.ContentHash == "" {
		t.Error("应写入内容哈希")
	}
	if n := e.outbox(g.ID); n != 0 {
		t.Errorf("批准之前不该有 outbox，实际 %d 条", n)
	}
	if e.balance() != 990 {
		t.Errorf("受理时就扣费（驳回 / 过期会退），余额应为 990，实际 %d", e.balance())
	}
	d, sum, err := e.gate.Detail(e.ctx, ws, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.EstFen != estFen {
		t.Errorf("估价应为 %d 分，实际 %d", estFen, d.EstFen)
	}
	if d.EffectivePrompt == "" || d.ContentHash != g.ContentHash {
		t.Errorf("记录里的生效提示词与哈希不对：%+v", d)
	}
	if sum.PendingCount != 1 || sum.PendingFen != estFen {
		t.Errorf("汇总不对：%+v", sum)
	}
}

// 同一个幂等键重放：返回同一条，不会多出第二条闸门记录。
func TestGate_幂等重放不产生第二条记录(t *testing.T) {
	e := newEnv(t)
	first := e.mustAccept("A", "same-key")
	second, err := e.accept("A", "same-key")
	if err != nil {
		t.Fatalf("重放不该报错：%v", err)
	}
	if second.Generation.ID != first || !second.Replayed {
		t.Fatalf("应返回同一条并标记重放：%+v", second)
	}
	if n := e.count(`select count(*) from gate_record`); n != 1 {
		t.Errorf("闸门记录应只有 1 条，实际 %d", n)
	}
	if e.balance() != 990 {
		t.Errorf("只扣一次，余额应为 990，实际 %d", e.balance())
	}
}

// I1：没有批准，上游绝不会被提交 —— 两道门各自成立。
func TestGate_I1_未批准绝不提交上游(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("未批准的视频", "k-1")

	// 第一道：任务还是 awaiting_approval，执行器领不到它。
	out, err := e.exec.Execute(e.ctx, id)
	if err != nil || out != genapp.OutcomeDuplicate {
		t.Fatalf("等待批准的任务不该被领走：%v %v", out, err)
	}
	if e.prov.count() != 0 {
		t.Fatalf("上游不该被提交，实际 %d 次", e.prov.count())
	}

	// 第二道：就算有人绕过受理把它改成 queued（旧数据、手工改库、将来某个入口漏了钩子），守卫仍然拦得住。
	if _, err := e.pool.Exec(e.ctx, `
		update generation set status = 'queued', deadline_at = now() + interval '1 hour' where id = $1`, id); err != nil {
		t.Fatal(err)
	}
	out, err = e.exec.Execute(e.ctx, id)
	if err != nil || out != genapp.OutcomeDone {
		t.Fatalf("守卫拦截后应判失败并结束：%v %v", out, err)
	}
	if e.prov.count() != 0 {
		t.Fatalf("守卫之后上游仍不该被提交，实际 %d 次", e.prov.count())
	}
	var code string
	_ = e.pool.QueryRow(e.ctx, `select coalesce(error_code,'') from generation where id = $1`, id).Scan(&code)
	if e.status(id) != gendomain.StatusFailed || code != genapp.ErrorCodeApprovalMissing {
		t.Errorf("应判失败且错误码为 approval_missing，实际 %s / %s", e.status(id), code)
	}
	if e.balance() != 1000 {
		t.Errorf("被拦下的任务应退款，余额应为 1000，实际 %d", e.balance())
	}
}

// 驳回过的记录同样不许提交：决定是 rejected 时，哪怕任务被改成 queued 也不放行。
func TestGate_I1_驳回后即使被改成queued也不提交(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("被驳回的视频", "k-1")
	if _, err := e.gate.Reject(e.ctx, ws, id, user, "不要了"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx,
		`update generation set status = 'queued', deadline_at = now() + interval '1 hour' where id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.exec.Execute(e.ctx, id); err != nil {
		t.Fatal(err)
	}
	if e.prov.count() != 0 {
		t.Fatalf("被驳回的任务不能提交上游，实际 %d 次", e.prov.count())
	}
}

// I2：同一内容并发 50 次受理（各用不同的幂等键），只有 1 条活任务、扣 1 次费、最多 1 次上游提交。
func TestGate_I2_并发50个受理同内容只有一条(t *testing.T) {
	e := newEnv(t)
	const n = 50
	ids := make([]int64, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			res, err := e.accept("完全相同的内容", "race-"+string(rune('A'+i/26))+string(rune('a'+i%26)))
			errs[i] = err
			if err == nil {
				ids[i] = res.Generation.ID
			}
		}(i)
	}
	wg.Wait()

	var winner int64
	wins := 0
	for i, err := range errs {
		switch {
		case err == nil:
			wins++
			winner = ids[i]
		case bizCode(err) != errcode.GateDuplicateLive:
			t.Fatalf("第 %d 个请求应成功或被判重复(40990)，实际：%v", i, err)
		}
	}
	if wins != 1 {
		t.Fatalf("同内容并发受理应只有 1 个成功，实际 %d 个", wins)
	}
	for i, err := range errs {
		if err == nil {
			continue
		}
		d := bizDetails(err)
		if d["existingId"] != itoa(winner) || d["existingState"] != gendomain.StatusAwaitingApproval {
			t.Fatalf("第 %d 个重复请求应告知已有任务 %d（等待批准），实际 %v", i, winner, d)
		}
	}
	if c := e.count(`select count(*) from generation`); c != 1 {
		t.Errorf("库里应只有 1 条任务，实际 %d", c)
	}
	if c := e.count(`select count(*) from gate_record`); c != 1 {
		t.Errorf("闸门记录应只有 1 条，实际 %d", c)
	}
	if e.balance() != 990 {
		t.Errorf("只该扣一次，余额应为 990，实际 %d", e.balance())
	}

	// 批准之后上游也只提交 1 次。
	e.mustApprove(winner)
	if _, err := e.exec.Execute(e.ctx, winner); err != nil {
		t.Fatal(err)
	}
	if e.prov.count() != 1 {
		t.Fatalf("上游只该被提交 1 次，实际 %d 次", e.prov.count())
	}
}

// 内容真的不同就不拦：提示词差一个字是另一件事。
func TestGate_不同内容不互相拦(t *testing.T) {
	e := newEnv(t)
	a := e.mustAccept("内容甲", "k-a")
	b := e.mustAccept("内容乙", "k-b")
	if a == b {
		t.Fatal("两条不同内容应各自一条任务")
	}
	if c := e.count(`select count(*) from generation where status = 'awaiting_approval'`); c != 2 {
		t.Errorf("应有 2 条等待批准，实际 %d", c)
	}
}

// 以前成功过的相同内容：允许再来一次（不静默复用旧结果），但在记录上提示"这个内容以前成功过"。
func TestGate_相同内容以前成功过只提示不拦截(t *testing.T) {
	e := newEnv(t)
	first := e.mustAccept("成功过的内容", "k-1")
	e.mustApprove(first)
	if _, err := e.exec.Execute(e.ctx, first); err != nil {
		t.Fatal(err)
	}
	if e.status(first) != gendomain.StatusSuccess {
		t.Fatalf("第一条应已成功，实际 %s", e.status(first))
	}

	second, err := e.accept("成功过的内容", "k-2")
	if err != nil {
		t.Fatalf("成功过的内容再来一次不该被拦：%v", err)
	}
	d, _, err := e.gate.Detail(e.ctx, ws, second.Generation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.PrevSuccessID != first {
		t.Errorf("应提示以前成功过的任务 %d，实际 %d", first, d.PrevSuccessID)
	}
}

// 前一条被驳回（已取消）之后，相同内容可以重新受理。
func TestGate_驳回后相同内容可重新受理(t *testing.T) {
	e := newEnv(t)
	first := e.mustAccept("会被驳回的内容", "k-1")
	if _, err := e.gate.Reject(e.ctx, ws, first, user, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.accept("会被驳回的内容", "k-2"); err != nil {
		t.Fatalf("前一条已取消，相同内容应能重新受理：%v", err)
	}
}

// I3：批准之后重复 / 并发 Execute，上游只被提交 1 次，并登记第一次提交的时间。
func TestGate_I3_批准后重复执行上游只提交一次(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("会被执行很多次的内容", "k-1")
	e.mustApprove(id)
	if n := e.outbox(id); n != 1 {
		t.Fatalf("批准应在同一事务里写下 1 条 outbox，实际 %d", n)
	}
	if e.status(id) != gendomain.StatusQueued {
		t.Fatalf("批准后应为 queued，实际 %s", e.status(id))
	}
	var deadlineSet bool
	_ = e.pool.QueryRow(e.ctx, `select deadline_at is not null from generation where id = $1`, id).Scan(&deadlineSet)
	if !deadlineSet {
		t.Error("批准时应写下死线")
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = e.exec.Execute(e.ctx, id)
		}()
	}
	wg.Wait()
	if e.prov.count() != 1 {
		t.Fatalf("上游只该被提交 1 次，实际 %d 次", e.prov.count())
	}
	var submitted bool
	_ = e.pool.QueryRow(e.ctx, `select submitted_at is not null from gate_record where generation_id = $1`, id).Scan(&submitted)
	if !submitted {
		t.Error("应登记第一次向上游提交的时间")
	}
}

// 免批准的模型（免费通道）：不进等待态，直接排队执行，也不留闸门记录。
func TestGate_免批准模型直接排队(t *testing.T) {
	e := newEnv(t)
	e.setPolicy(boolPtr(false), false)
	res, err := e.accept("免费通道的视频", "k-1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Generation.Status != gendomain.StatusQueued {
		t.Fatalf("免批准应直接 queued，实际 %s", res.Generation.Status)
	}
	if e.outbox(res.Generation.ID) != 1 {
		t.Error("免批准应照常写 outbox")
	}
	if c := e.count(`select count(*) from gate_record`); c != 0 {
		t.Errorf("免批准不该有闸门记录，实际 %d 条", c)
	}
	if _, err := e.exec.Execute(e.ctx, res.Generation.ID); err != nil {
		t.Fatal(err)
	}
	if e.prov.count() != 1 {
		t.Fatalf("免批准的任务应正常提交，实际 %d 次", e.prov.count())
	}
}

// 非视频默认不管；闸门总开关关掉后视频也不管。
func TestGate_非视频与总开关(t *testing.T) {
	e := newEnv(t)
	e.svc.SetQuoter(fakeQuoter{credits: 10, resultType: "image"})
	res, err := e.accept("一张图", "k-img")
	if err != nil {
		t.Fatal(err)
	}
	if res.Generation.Status != gendomain.StatusQueued {
		t.Fatalf("图片默认不要批准，实际 %s", res.Generation.Status)
	}

	e.svc.SetQuoter(fakeQuoter{credits: 10, resultType: "video"})
	e.st.setBool(settings.GateEnabled, false)
	res, err = e.accept("闸门关闭时的视频", "k-off")
	if err != nil {
		t.Fatal(err)
	}
	if res.Generation.Status != gendomain.StatusQueued {
		t.Fatalf("闸门关闭时视频也直接排队，实际 %s", res.Generation.Status)
	}
	if _, err := e.exec.Execute(e.ctx, res.Generation.ID); err != nil {
		t.Fatal(err)
	}
	if e.prov.count() != 1 {
		t.Fatalf("闸门关闭时守卫不该拦，实际提交 %d 次", e.prov.count())
	}
}

// 重启后仍在：等待批准的任务没有任何内存状态，新实例照样能列出、批准、提交。
func TestGate_重启后仍在(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("重启前受理的内容", "k-1")

	restarted := e.newGate() // 模拟进程重启：新服务实例，什么都不带
	items, _, err := restarted.Pending(e.ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].GenerationID != id {
		t.Fatalf("重启后应仍能列出这条待批准任务：%+v", items)
	}
	e.gate = restarted
	e.exec.SetGuard(restarted)
	e.mustApprove(id)
	if _, err := e.exec.Execute(e.ctx, id); err != nil {
		t.Fatal(err)
	}
	if e.prov.count() != 1 || e.status(id) != gendomain.StatusSuccess {
		t.Fatalf("重启后批准应能正常完成：提交 %d 次，状态 %s", e.prov.count(), e.status(id))
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
