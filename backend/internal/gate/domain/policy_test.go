package domain

import (
	"reflect"
	"testing"
)

func ptr(b bool) *bool { return &b }

// 默认规则：视频要批准，免费通道标 approve=false 免批准，其它类型默认不管；闸门关了谁都不管。
func TestRequiresApproval(t *testing.T) {
	on := Config{Enabled: true}
	cases := []struct {
		name       string
		cfg        Config
		p          ModelPolicy
		resultType string
		want       bool
	}{
		{"视频默认要批准", on, ModelPolicy{}, "video", true},
		{"图片默认不要", on, ModelPolicy{}, "image", false},
		{"文本默认不要", on, ModelPolicy{}, "text", false},
		{"免费视频通道标了免批准", on, ModelPolicy{Approve: ptr(false)}, "video", false},
		{"图片也可以强制批准", on, ModelPolicy{Approve: ptr(true)}, "image", true},
		{"闸门关闭", Config{Enabled: false}, ModelPolicy{}, "video", false},
		{"闸门关闭时强制批准也不生效", Config{Enabled: false}, ModelPolicy{Approve: ptr(true)}, "video", false},
	}
	for _, c := range cases {
		if got := c.cfg.RequiresApproval(c.p, c.resultType); got != c.want {
			t.Errorf("%s：期望 %v，实际 %v", c.name, c.want, got)
		}
	}
}

// 估价口径与积分计价一致：按秒不乘张数，按千字向上取整，其余按张数。
func TestEstimateFen(t *testing.T) {
	cases := []struct {
		name              string
		unit              string
		per               int64
		count, dur, runes int
		want              int64
	}{
		{"按秒 10 秒", "per_second", 35, 1, 10, 0, 350},
		{"按秒不乘张数", "per_second", 35, 4, 10, 0, 350},
		{"按秒缺省 5 秒", "per_second", 35, 1, 0, 0, 175},
		{"按张乘张数", "per_image", 20, 4, 0, 0, 80},
		{"按次", "per_time", 100, 1, 0, 0, 100},
		{"按张数为 0 当 1", "per_image", 20, 0, 0, 0, 20},
		{"按千字向上取整", "per_kchar", 10, 1, 0, 1001, 20},
		{"按千字至少 1", "per_kchar", 10, 1, 0, 0, 10},
		{"免费通道价 0", "per_second", 0, 1, 10, 0, 0},
		{"负价按 0", "per_second", -5, 1, 10, 0, 0},
		{"溢出封顶", "per_second", 1 << 50, 1, 1 << 30, 0, maxFen},
	}
	for _, c := range cases {
		if got := EstimateFen(c.unit, c.per, c.count, c.dur, c.runes); got != c.want {
			t.Errorf("%s：期望 %d，实际 %d", c.name, c.want, got)
		}
	}
}

// I5：机检有错、策略要求评审会而没过，都必须明确放行。
func TestOverrides(t *testing.T) {
	if got := RequiredOverrides(0, false, ""); len(got) != 0 {
		t.Errorf("无问题不需要放行项，实际 %v", got)
	}
	if got := RequiredOverrides(2, false, ""); !reflect.DeepEqual(got, []string{OverrideLint}) {
		t.Errorf("机检有错应需要 lint，实际 %v", got)
	}
	if got := RequiredOverrides(0, true, ""); !reflect.DeepEqual(got, []string{OverrideCouncil}) {
		t.Errorf("要求评审会而没开过应需要 council，实际 %v", got)
	}
	if got := RequiredOverrides(0, true, "BLOCKED"); !reflect.DeepEqual(got, []string{OverrideCouncil}) {
		t.Errorf("评审会没通过应需要 council，实际 %v", got)
	}
	if got := RequiredOverrides(0, true, CouncilReady); len(got) != 0 {
		t.Errorf("评审会通过不需要放行，实际 %v", got)
	}
	if got := RequiredOverrides(1, true, "BLOCKED"); !reflect.DeepEqual(got, []string{OverrideLint, OverrideCouncil}) {
		t.Errorf("两项都有问题应都需要，实际 %v", got)
	}

	req := []string{OverrideLint, OverrideCouncil}
	if got := MissingOverrides(req, []string{OverrideLint}); !reflect.DeepEqual(got, []string{OverrideCouncil}) {
		t.Errorf("只放行 lint 应还缺 council，实际 %v", got)
	}
	if got := MissingOverrides(req, []string{OverrideCouncil, OverrideLint, "多余"}); len(got) != 0 {
		t.Errorf("放行齐了不应缺项，实际 %v", got)
	}
	if got := MissingOverrides(nil, nil); len(got) != 0 {
		t.Errorf("不需要放行就不缺，实际 %v", got)
	}
	if KnownOverride("lnit") || !KnownOverride("lint") || !KnownOverride("council") {
		t.Error("放行项白名单不对")
	}
}
