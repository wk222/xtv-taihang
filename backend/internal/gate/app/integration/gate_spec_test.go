//go:build integration

package integration

import (
	"reflect"
	"testing"

	gaterepo "github.com/li904338203/tabtv/backend/internal/gate/repo"
)

// 受理时规格落库：时长、条数、计价数量与单价、用户参数里的画幅 / 清晰度 / 音频，
// 待批准列表、详情、账本读到的是同一份，而且「数量 × 单价」等于总价。
func TestGateSpec_受理时落库_列表详情账本读到同一份(t *testing.T) {
	e := newEnv(t)
	id := e.mustAcceptWith("四只狗并排坐着", "k-spec", map[string]any{
		"aspect_ratio": "9:16", "resolution": "720p", "audio": false, "seed": 42,
	})

	d, _, err := e.gate.Detail(e.ctx, ws, id)
	if err != nil {
		t.Fatal(err)
	}
	s := d.Spec
	if s.DurationSec != durationSec || s.Count != 1 || s.PriceUnit != "per_second" ||
		s.Units != durationSec || s.FenPerUnit != fenPerSecond {
		t.Fatalf("规格不对（期望 %d 秒 / 1 条 / per_second / 数量 %d / 单价 %d）：%+v",
			durationSec, durationSec, fenPerSecond, s)
	}
	if s.AspectRatio != "9:16" || s.Resolution != "720p" {
		t.Errorf("画幅 / 清晰度应取自参数，实际 %q / %q", s.AspectRatio, s.Resolution)
	}
	if s.Audio == nil || *s.Audio {
		t.Errorf("参数写了 audio=false，应记为 false（不是缺省），实际 %v", s.Audio)
	}
	if s.Units*s.FenPerUnit != d.EstFen {
		t.Errorf("卡上的算式与总价对不上：%d × %d ≠ %d", s.Units, s.FenPerUnit, d.EstFen)
	}

	pending, _, err := e.gate.Pending(e.ctx, ws)
	if err != nil || len(pending) != 1 {
		t.Fatalf("待批准列表应有 1 条：%v %v", len(pending), err)
	}
	if pending[0].Spec.AspectRatio != "9:16" || pending[0].Spec.Units != durationSec {
		t.Errorf("待批准列表里的规格应与详情一致：%+v", pending[0].Spec)
	}

	e.mustApprove(id)
	ledger, _, _, err := e.gate.Ledger(e.ctx, ws, 20, "")
	if err != nil || len(ledger) != 1 {
		t.Fatalf("账本应有 1 条：%v %v", len(ledger), err)
	}
	if ledger[0].Spec.Resolution != "720p" || ledger[0].Spec.FenPerUnit != fenPerSecond {
		t.Errorf("账本里的规格应与受理时一致：%+v", ledger[0].Spec)
	}
}

// 参数里没写的画幅 / 清晰度 / 音频就是没有：不替上游编一个默认值出来，卡片上也不会显示。
func TestGateSpec_参数里没写的不编造(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("只有提示词", "k-bare")
	d, _, err := e.gate.Detail(e.ctx, ws, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Spec.AspectRatio != "" || d.Spec.Resolution != "" || d.Spec.Audio != nil {
		t.Fatalf("没写的可选项应缺省，实际 %+v", d.Spec)
	}
	if d.Spec.Count != 1 || d.Spec.DurationSec != durationSec {
		t.Errorf("必有项应有值，实际 %+v", d.Spec)
	}
}

// 批准的是「当时看到的那一版」：受理之后改了模型单价，这张卡上的单价、总价与算式都不变。
// 如果规格是读的时候现算的，批准的人看到的就不是受理时的数字，审计也对不上。
func TestGateSpec_受理后改单价不改卡上的数字(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("A", "k-freeze")
	before, _, err := e.gate.Detail(e.ctx, ws, id)
	if err != nil {
		t.Fatal(err)
	}

	if err := e.gateRepo.UpsertPolicy(e.ctx, gaterepo.Policy{
		ModelCode: modelCode, FenPerUnit: fenPerSecond * 100,
	}); err != nil {
		t.Fatal(err)
	}
	// 前提：单价确实改成功了。否则下面「没变」只是因为什么都没发生。
	if pol, err := e.gateRepo.GetPolicy(e.ctx, modelCode); err != nil || pol.FenPerUnit != fenPerSecond*100 {
		t.Fatalf("单价没有改成功：%+v %v", pol, err)
	}

	after, _, err := e.gate.Detail(e.ctx, ws, id)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.Spec, after.Spec) {
		t.Errorf("受理后改单价，卡上的规格不该变：之前 %+v 之后 %+v", before.Spec, after.Spec)
	}
	if after.Spec.FenPerUnit != fenPerSecond || after.EstFen != estFen {
		t.Errorf("单价应仍是受理时的 %d、总价 %d，实际 %d / %d", fenPerSecond, estFen, after.Spec.FenPerUnit, after.EstFen)
	}
}

// 旧记录（迁移 09003 之前受理的）规格列是 {}：详情与列表照常读得出来，规格是零值（界面据此不显示规格行）。
// 不能因为加了一列，让整张待批准列表读不出。
func TestGateSpec_旧记录没有规格也读得出来(t *testing.T) {
	e := newEnv(t)
	id := e.mustAccept("旧记录", "k-legacy")
	if _, err := e.pool.Exec(e.ctx, `update gate_record set spec = '{}'::jsonb where generation_id = $1`, id); err != nil {
		t.Fatal(err)
	}

	d, _, err := e.gate.Detail(e.ctx, ws, id)
	if err != nil {
		t.Fatalf("旧记录详情应读得出来：%v", err)
	}
	if d.Spec.Count != 0 || d.Spec.Units != 0 || d.Spec.AspectRatio != "" || d.Spec.Audio != nil {
		t.Errorf("旧记录规格应是零值，实际 %+v", d.Spec)
	}
	if d.EstFen != estFen {
		t.Errorf("规格缺失不影响总价，期望 %d，实际 %d", estFen, d.EstFen)
	}
	pending, _, err := e.gate.Pending(e.ctx, ws)
	if err != nil || len(pending) != 1 {
		t.Fatalf("旧记录应仍在待批准列表里：%d 条 %v", len(pending), err)
	}
}
