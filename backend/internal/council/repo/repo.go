// Package repo 是评审会的数据访问层（表 council_run，迁移 09002）。
package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/li904338203/tabtv/backend/internal/council/domain"
)

var (
	ErrNotFound = errors.New("评审记录不存在")
	// ErrNotRunning 记录已经不在进行中（会已经开完、被判失败或被取消）：不再接受改动。
	// 引擎收到它就停：另一边已经有了结论，这边再写会把它盖掉。
	ErrNotRunning = errors.New("评审会已经结束，不再接受改动")
)

type Repo struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

const cols = `id, workspace_id, generation_id, status, coalesce(verdict,''), version, config, input,
	rounds, final_text, coalesce(final_hash,''), lint, coalesce(note,''), coalesce(error,''),
	started_at, updated_at, finished_at`

func scan(row pgx.Row) (domain.Run, error) {
	var (
		r                       domain.Run
		status                  string
		config, rounds, lintRaw []byte
	)
	err := row.Scan(&r.ID, &r.WorkspaceID, &r.GenerationID, &status, &r.Verdict, &r.Version, &config, &r.Input,
		&rounds, &r.FinalText, &r.FinalHash, &lintRaw, &r.Note, &r.Error,
		&r.StartedAt, &r.UpdatedAt, &r.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Run{}, ErrNotFound
	}
	if err != nil {
		return domain.Run{}, err
	}
	r.Status = domain.Status(status)
	if err := json.Unmarshal(config, &r.Config); err != nil {
		return domain.Run{}, fmt.Errorf("评审记录 %d 的配置读不出来：%w", r.ID, err)
	}
	if err := json.Unmarshal(rounds, &r.Rounds); err != nil {
		return domain.Run{}, fmt.Errorf("评审记录 %d 的轮次读不出来：%w", r.ID, err)
	}
	if r.Rounds == nil {
		r.Rounds = []domain.Round{}
	}
	_ = json.Unmarshal(lintRaw, &r.Lint)
	if r.Lint.Errors == nil {
		r.Lint.Errors = []domain.LintIssue{}
	}
	if r.Lint.Warnings == nil {
		r.Lint.Warnings = []domain.LintIssue{}
	}
	return r, nil
}

// Begin 为一个生成任务建评审会记录；这个任务已经有记录时原样取回（created=false）。
//
// 唯一键是 generation_id：任务重试、消息重放都落回同一行，所以「同一个任务不会开两场会」
// 由库里的约束保证，不靠先查再插。
func (r *Repo) Begin(ctx context.Context, run domain.Run) (domain.Run, bool, error) {
	cfg, err := json.Marshal(run.Config)
	if err != nil {
		return domain.Run{}, false, err
	}
	tag, err := r.pool.Exec(ctx, `
		insert into council_run (id, workspace_id, generation_id, status, version, config, input, final_text,
			started_at, updated_at)
		values ($1,$2,$3,'running',$4,$5,$6,$6, now(), now())
		on conflict (generation_id) do nothing`,
		run.ID, run.WorkspaceID, run.GenerationID, run.Version, cfg, run.Input)
	if err != nil {
		return domain.Run{}, false, err
	}
	got, err := r.ByGeneration(ctx, run.GenerationID)
	return got, tag.RowsAffected() > 0, err
}

// ByGeneration 按任务取记录（执行侧用，没有工作区上下文）。
func (r *Repo) ByGeneration(ctx context.Context, generationID int64) (domain.Run, error) {
	return scan(r.pool.QueryRow(ctx, `select `+cols+` from council_run where generation_id = $1`, generationID))
}

// ByGenerationInWorkspace 按工作区取任务的评审记录（接口用）。
func (r *Repo) ByGenerationInWorkspace(ctx context.Context, workspaceID, generationID int64) (domain.Run, error) {
	return scan(r.pool.QueryRow(ctx, `select `+cols+`
		from council_run where generation_id = $1 and workspace_id = $2`, generationID, workspaceID))
}

// ByIDInWorkspace 按记录号取（审批卡上带的是闸门找到的评审记录号）。别的工作区的记录一律按不存在处理。
func (r *Repo) ByIDInWorkspace(ctx context.Context, workspaceID, id int64) (domain.Run, error) {
	return scan(r.pool.QueryRow(ctx, `select `+cols+`
		from council_run where id = $1 and workspace_id = $2`, id, workspaceID))
}

// Reopen 把失败 / 被取消的记录重新置为进行中（同一个任务重试时接着已完成的轮次往下开）。
// 清掉上次的错误与结束时间；记录不是 failed / cancelled 时不动，返回 false。
func (r *Repo) Reopen(ctx context.Context, id int64) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		update council_run set status = 'running', error = null, finished_at = null, updated_at = now()
		where id = $1 and status in ('failed','cancelled')`, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// Save 把整份记录写回（引擎每一步之后调用；终态也走这里）。
//
// 带「库里现在是进行中」的条件：会已经开完、被判失败、被取消之后，迟到的写入一律作废（ErrNotRunning），
// 不会把另一边已经落定的结论盖掉。配置与输入开会时定下，之后不改。
func (r *Repo) Save(ctx context.Context, run *domain.Run) error {
	rounds, err := json.Marshal(run.Rounds)
	if err != nil {
		return err
	}
	lint, err := json.Marshal(run.Lint)
	if err != nil {
		return err
	}
	tag, err := r.pool.Exec(ctx, `
		update council_run set status = $2, verdict = nullif($3,''), rounds = $4, final_text = $5,
			final_hash = nullif($6,''), lint = $7, note = nullif($8,''), error = nullif($9,''),
			finished_at = $10, updated_at = now()
		where id = $1 and status = 'running'`,
		run.ID, string(run.Status), run.Verdict, rounds, run.FinalText,
		run.FinalHash, lint, run.Note, run.Error, run.FinishedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotRunning
	}
	return nil
}

// Stale 取进行中却已久没写过的记录，最久没动的在前，最多 limit 条。
//
// 开着的会每走一步都会写一次记录（Save 会刷新 updated_at），久不写说明开会的那一边已经不在了
// （进程被杀）。是不是孤儿还要看任务的状态，那是应用层的事（见 app.Service.Sweep）。
func (r *Repo) Stale(ctx context.Context, idleFor time.Duration, limit int) ([]domain.Run, error) {
	rows, err := r.pool.Query(ctx, `select `+cols+` from council_run
		where status = 'running' and updated_at < $1 order by updated_at, id limit $2`,
		time.Now().Add(-idleFor), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Run{}
	for rows.Next() {
		run, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

// MinReviewedRunes 定稿至少这么长才算「评审过的提示词」：太短的文字会碰巧出现在任何提示词里。
const MinReviewedRunes = 12

// FindReviewed 找工作区里开完了的会：它的定稿整段出现在 prompt 里。
// 闸门用它回答「这段要花钱的提示词评审过没有」。同一段文字有通过的会就取通过的，其次取最近的。
// 没有则返回 ErrNotFound。
func (r *Repo) FindReviewed(ctx context.Context, workspaceID int64, prompt string) (domain.Run, error) {
	return scan(r.pool.QueryRow(ctx, `select `+cols+` from council_run
		where workspace_id = $1 and verdict is not null
		  and char_length(final_text) >= $3 and strpos($2, final_text) > 0
		order by (verdict = 'READY') desc, finished_at desc limit 1`,
		workspaceID, prompt, MinReviewedRunes))
}
