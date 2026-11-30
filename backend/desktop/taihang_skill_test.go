package desktop

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/li904338203/tabtv/backend/internal/platform/resources"
)

// 视频出片技能：首次启动装上并启用；用户改过 / 停用之后重启不会被覆盖；正文钉住那几条不能丢的规则。
func TestBoot_视频出片技能装上且不覆盖用户的改动(t *testing.T) {
	if _, err := resources.Postgres(); err != nil {
		t.Skipf("没有 PG 二进制：%v", err)
	}
	t.Setenv("TABTV_DATA_DIR", t.TempDir())
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()

	rt, err := Boot(ctx, log)
	if err != nil {
		t.Fatal(err)
	}
	db, err := pgx.Connect(ctx, rt.DB.DSN())
	if err != nil {
		t.Fatal(err)
	}
	var enabled bool
	var body string
	var version int
	q := `select is_enabled, body, version from agent_skill where code = $1`
	if err := db.QueryRow(ctx, q, gateSkillCode).Scan(&enabled, &body, &version); err != nil {
		t.Fatalf("技能应当已写入：%v", err)
	}
	if !enabled {
		t.Error("技能应当已启用")
	}
	for _, must := range []string{
		"taihang_council", "params.duration", "durationSec", "wait=false", "等待批准",
		"不要想办法绕过", "没有看过成片", "{{state}}",
	} {
		if !strings.Contains(body, must) {
			t.Errorf("技能正文丢了关键内容 %q", must)
		}
	}

	// 用户停用并改了名之后重启：保持原样。
	if _, err := db.Exec(ctx, `update agent_skill set is_enabled = false, name = '我改过的名字' where code = $1`, gateSkillCode); err != nil {
		t.Fatal(err)
	}
	db.Close(ctx)
	rt.Close(ctx)

	rt2, err := Boot(ctx, log)
	if err != nil {
		t.Fatal(err)
	}
	defer rt2.Close(ctx)
	db2, err := pgx.Connect(ctx, rt2.DB.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close(ctx)
	var name string
	var enabled2 bool
	var n int
	if err := db2.QueryRow(ctx, `select name, is_enabled from agent_skill where code = $1`, gateSkillCode).Scan(&name, &enabled2); err != nil {
		t.Fatal(err)
	}
	if name != "我改过的名字" || enabled2 {
		t.Errorf("重启不该覆盖用户的改动：name=%q enabled=%v", name, enabled2)
	}
	_ = db2.QueryRow(ctx, `select count(*) from agent_skill where code = $1`, gateSkillCode).Scan(&n)
	if n != 1 {
		t.Errorf("技能不该重复写入：%d 条", n)
	}
}
