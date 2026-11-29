// Package repo 是付费闸门的数据访问层（表 gate_record、gate_model_policy，迁移 09001）。
package repo

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/li904338203/tabtv/backend/internal/gate/domain"
)

var ErrNotFound = errors.New("闸门记录不存在")

type Repo struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

// Record 是一条闸门记录（一条受管辖的任务一行）。
type Record struct {
	GenerationID    int64
	WorkspaceID     int64
	ContentHash     string
	ModelCode       string
	OperationCode   string
	ResultType      string
	EstFen          int64
	Spec            json.RawMessage // 受理时算好的规格与计价算式（domain.Spec 的 JSON，迁移 09003）；旧记录是 {}
	EffectivePrompt string
	InputsBrief     json.RawMessage
	Lint            json.RawMessage
	RequireCouncil  bool
	CouncilRunID    int64
	CouncilVerdict  string
	PrevSuccessID   int64
	RequestedBy     int64
	RequestedAt     time.Time
	ExpiresAt       time.Time
	// Decision 为空表示还没有决定。
	Decision    string
	DecidedAt   *time.Time
	DecidedBy   int64
	Overrides   json.RawMessage
	Note        string
	SubmittedAt *time.Time
}

// Row 是闸门记录加上任务本身的几个字段（列表与详情用）。
type Row struct {
	Record
	ProjectID int64
	NodeID    string
	GenStatus string
}

const recCols = `r.generation_id, r.workspace_id, r.content_hash, r.model_code, r.operation_code,
	r.result_type, r.est_fen, r.effective_prompt, r.inputs_brief, r.lint, r.require_council,
	coalesce(r.council_run_id,0), coalesce(r.council_verdict,''), coalesce(r.prev_success_id,0),
	r.requested_by, r.requested_at, r.expires_at, coalesce(r.decision,''), r.decided_at,
	coalesce(r.decided_by,0), r.overrides, coalesce(r.note,''), r.submitted_at, r.spec`

// recTargets 与 recCols 一一对应、顺序一致：列与扫描目标错位不会编译报错，只会把数据读进别的字段。
func recTargets(r *Record) []any {
	return []any{&r.GenerationID, &r.WorkspaceID, &r.ContentHash, &r.ModelCode, &r.OperationCode,
		&r.ResultType, &r.EstFen, &r.EffectivePrompt, &r.InputsBrief, &r.Lint, &r.RequireCouncil,
		&r.CouncilRunID, &r.CouncilVerdict, &r.PrevSuccessID,
		&r.RequestedBy, &r.RequestedAt, &r.ExpiresAt, &r.Decision, &r.DecidedAt,
		&r.DecidedBy, &r.Overrides, &r.Note, &r.SubmittedAt, &r.Spec}
}

func scanRow(row pgx.Row) (Row, error) {
	var x Row
	err := row.Scan(append(recTargets(&x.Record), &x.ProjectID, &x.NodeID, &x.GenStatus)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return Row{}, ErrNotFound
	}
	return x, err
}

const rowFrom = `, g.project_id, coalesce(g.node_id,''), g.status
	from gate_record r join generation g on g.id = r.generation_id `

// InsertInTx 在受理的事务里写下闸门记录。
func (r *Repo) InsertInTx(ctx context.Context, tx pgx.Tx, x Record) error {
	_, err := tx.Exec(ctx, `
		insert into gate_record (generation_id, workspace_id, content_hash, model_code, operation_code,
			result_type, est_fen, effective_prompt, inputs_brief, lint, require_council,
			council_run_id, council_verdict, prev_success_id, requested_by, requested_at, expires_at, spec)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,
			nullif($12::bigint,0), nullif($13,''), nullif($14::bigint,0), $15, now(), $16, $17)`,
		x.GenerationID, x.WorkspaceID, x.ContentHash, x.ModelCode, x.OperationCode,
		x.ResultType, x.EstFen, x.EffectivePrompt, jsonOr(x.InputsBrief, "[]"), jsonOr(x.Lint, "{}"),
		x.RequireCouncil, x.CouncilRunID, x.CouncilVerdict, x.PrevSuccessID, x.RequestedBy, x.ExpiresAt,
		jsonOr(x.Spec, "{}"))
	return err
}

func jsonOr(b json.RawMessage, def string) []byte {
	if len(b) == 0 {
		return []byte(def)
	}
	return b
}

// GetRow 按工作区取一条记录（带任务的状态、项目、节点）。
func (r *Repo) GetRow(ctx context.Context, workspaceID, generationID int64) (Row, error) {
	return scanRow(r.pool.QueryRow(ctx, `select `+recCols+rowFrom+`
		where r.generation_id = $1 and r.workspace_id = $2`, generationID, workspaceID))
}

// Get 只按任务 ID 取记录（执行器的守卫用，没有工作区上下文）。
func (r *Repo) Get(ctx context.Context, generationID int64) (Record, error) {
	row, err := scanRow(r.pool.QueryRow(ctx, `select `+recCols+rowFrom+`
		where r.generation_id = $1`, generationID))
	return row.Record, err
}

// LockInTx 在事务里锁住记录再读（批准要在锁内判断决定与预算）。
func (r *Repo) LockInTx(ctx context.Context, tx pgx.Tx, workspaceID, generationID int64) (Record, error) {
	var x Record
	err := tx.QueryRow(ctx, `select `+recCols+` from gate_record r
		where r.generation_id = $1 and r.workspace_id = $2 for update`, generationID, workspaceID).
		Scan(recTargets(&x)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	return x, err
}

// ApproveInTx 在批准的事务里记下决定。带 `decision is null` 条件：同一条记录只能被决定一次。
func (r *Repo) ApproveInTx(ctx context.Context, tx pgx.Tx, generationID, by int64,
	overrides []string, note string) (bool, error) {
	ov, _ := json.Marshal(nonNil(overrides))
	tag, err := tx.Exec(ctx, `
		update gate_record set decision = 'approved', decided_at = now(), decided_by = nullif($2::bigint,0),
			overrides = $3, note = nullif($4,'')
		where generation_id = $1 and decision is null`, generationID, by, ov, note)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Decide 记下驳回 / 过期。一条语句同时要求「记录还没决定」与「任务还在等待批准」，
// 所以它与批准互斥：谁先改到谁赢，另一方影响 0 行。workspaceID 为 0 表示不限工作区（过期扫描用）。
func (r *Repo) Decide(ctx context.Context, workspaceID, generationID int64, decision string,
	by int64, note string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		update gate_record r set decision = $3, decided_at = now(), decided_by = nullif($4::bigint,0),
			note = nullif($5,'')
		from generation g
		where r.generation_id = $1 and ($2::bigint = 0 or r.workspace_id = $2)
		  and r.decision is null and g.id = r.generation_id and g.status = 'awaiting_approval'`,
		generationID, workspaceID, decision, by, note)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// MarkSubmitted 登记第一次向上游提交的时间（只记第一次）。
func (r *Repo) MarkSubmitted(ctx context.Context, generationID int64) error {
	_, err := r.pool.Exec(ctx, `
		update gate_record set submitted_at = coalesce(submitted_at, now())
		where generation_id = $1`, generationID)
	return err
}

// ListPending 待批准列表（按受理时间新到旧）。
func (r *Repo) ListPending(ctx context.Context, workspaceID int64, limit int) ([]Row, error) {
	rows, err := r.pool.Query(ctx, `select `+recCols+rowFrom+`
		where r.workspace_id = $1 and r.decision is null and g.status = 'awaiting_approval'
		order by r.requested_at desc, r.generation_id desc limit $2`, workspaceID, limit)
	return collect(rows, err)
}

// ListLedger 已决定的记录（批准 / 驳回 / 过期），按决定时间新到旧；游标是上一页最后一条的（决定时间, 任务 ID）。
func (r *Repo) ListLedger(ctx context.Context, workspaceID int64, limit int,
	beforeAt time.Time, beforeID int64) ([]Row, error) {
	if beforeID == 0 {
		beforeAt, beforeID = time.Now().Add(24*time.Hour), 1<<62
	}
	rows, err := r.pool.Query(ctx, `select `+recCols+rowFrom+`
		where r.workspace_id = $1 and r.decision is not null and (r.decided_at, r.generation_id) < ($2, $3)
		order by r.decided_at desc, r.generation_id desc limit $4`,
		workspaceID, beforeAt, beforeID, limit)
	return collect(rows, err)
}

func collect(rows pgx.Rows, err error) ([]Row, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		x, err := scanRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// Totals 是账本顶部的汇总。
type Totals struct {
	PendingCount       int
	PendingFen         int64
	SinceApprovedCount int
	SinceApprovedFen   int64
}

// Totals 汇总待批准与自 since 起已批准的金额。
func (r *Repo) Totals(ctx context.Context, workspaceID int64, since time.Time) (Totals, error) {
	var t Totals
	err := r.pool.QueryRow(ctx, `
		select
		  (select count(*) from gate_record r join generation g on g.id = r.generation_id
		    where r.workspace_id = $1 and r.decision is null and g.status = 'awaiting_approval'),
		  (select coalesce(sum(r.est_fen),0) from gate_record r join generation g on g.id = r.generation_id
		    where r.workspace_id = $1 and r.decision is null and g.status = 'awaiting_approval'),
		  (select count(*) from gate_record where workspace_id = $1 and decision = 'approved' and decided_at >= $2),
		  (select coalesce(sum(est_fen),0) from gate_record
		    where workspace_id = $1 and decision = 'approved' and decided_at >= $2)`,
		workspaceID, since).Scan(&t.PendingCount, &t.PendingFen, &t.SinceApprovedCount, &t.SinceApprovedFen)
	return t, err
}

// SumApprovedFenInTx 在批准的事务里统计自 since 起已批准的金额（调用方先拿预算锁）。
func (r *Repo) SumApprovedFenInTx(ctx context.Context, tx pgx.Tx, workspaceID int64, since time.Time) (int64, error) {
	var n int64
	err := tx.QueryRow(ctx, `
		select coalesce(sum(est_fen),0) from gate_record
		where workspace_id = $1 and decision = 'approved' and decided_at >= $2`, workspaceID, since).Scan(&n)
	return n, err
}

// BudgetLockKeys 是预算锁的两个键：类别 7001 + 工作区。
// 导出是给测试用的：测试要先占住这把锁，证明批准确实在等它（并发赛跑的用例太容易侥幸通过）。
func BudgetLockKeys(workspaceID int64) (class, key int32) {
	return 7001, int32(workspaceID % 2147483647)
}

// LockBudgetInTx 取预算锁（事务级咨询锁）：同一工作区的批准串行化，预算判定才不会被并发批准一起绕过。
func (r *Repo) LockBudgetInTx(ctx context.Context, tx pgx.Tx, workspaceID int64) error {
	class, key := BudgetLockKeys(workspaceID)
	_, err := tx.Exec(ctx, `select pg_advisory_xact_lock($1::int, $2::int)`, class, key)
	return err
}

// Expirable 是一条到期没人决定的记录。
type Expirable struct{ GenerationID, WorkspaceID int64 }

// ListExpired 到期仍未决定的记录。
func (r *Repo) ListExpired(ctx context.Context, limit int) ([]Expirable, error) {
	return r.pairs(ctx, `
		select generation_id, workspace_id from gate_record
		where decision is null and expires_at <= now() order by expires_at limit $1`, limit)
}

// ListDecidedButWaiting 已经决定了驳回 / 过期、任务却还停在等待批准的记录（决定写了、取消没做完就崩了）。
func (r *Repo) ListDecidedButWaiting(ctx context.Context, limit int) ([]Expirable, error) {
	return r.pairs(ctx, `
		select r.generation_id, r.workspace_id from gate_record r join generation g on g.id = r.generation_id
		where r.decision in ('rejected','expired') and g.status = 'awaiting_approval' limit $1`, limit)
}

func (r *Repo) pairs(ctx context.Context, sql string, limit int) ([]Expirable, error) {
	rows, err := r.pool.Query(ctx, sql, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Expirable
	for rows.Next() {
		var x Expirable
		if err := rows.Scan(&x.GenerationID, &x.WorkspaceID); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// CloseOrphans 把「没人决定、任务却已经被别的途径取消 / 判失败了」的记录收尾成驳回
// （用户在任务列表里直接点了取消，走的是通用的取消，不经过闸门）。返回收尾了几条。
func (r *Repo) CloseOrphans(ctx context.Context) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
		update gate_record r set decision = 'rejected', decided_at = now(),
			note = coalesce(r.note, '批准前任务已被取消')
		from generation g
		where g.id = r.generation_id and r.decision is null and g.status in ('cancelled','failed')`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// MediaChecksums 取一批媒体对象的内容校验和（没有校验和的值为空串）。
func (r *Repo) MediaChecksums(ctx context.Context, workspaceID int64, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.pool.Query(ctx, `
		select id, coalesce(checksum,'') from media_object where workspace_id = $1 and id = any($2)`,
		workspaceID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var sum string
		if err := rows.Scan(&id, &sum); err != nil {
			return nil, err
		}
		out[id] = sum
	}
	return out, rows.Err()
}

// Policy 是模型级策略的一行。
type Policy struct {
	ModelCode      string
	Approve        *bool
	FenPerUnit     int64
	RequireCouncil bool
	UpdatedAt      time.Time
}

// GetPolicy 取一个模型的策略；没有行时返回零值（全部取默认）。
func (r *Repo) GetPolicy(ctx context.Context, modelCode string) (domain.ModelPolicy, error) {
	var p domain.ModelPolicy
	err := r.pool.QueryRow(ctx, `
		select approve, fen_per_unit, require_council from gate_model_policy where model_code = $1`,
		modelCode).Scan(&p.Approve, &p.FenPerUnit, &p.RequireCouncil)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ModelPolicy{}, nil
	}
	return p, err
}

// ListPolicies 全部已设置的策略。
func (r *Repo) ListPolicies(ctx context.Context) ([]Policy, error) {
	rows, err := r.pool.Query(ctx, `
		select model_code, approve, fen_per_unit, require_council, updated_at
		from gate_model_policy order by model_code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Policy
	for rows.Next() {
		var p Policy
		if err := rows.Scan(&p.ModelCode, &p.Approve, &p.FenPerUnit, &p.RequireCouncil, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpsertPolicy 写入一个模型的策略。
func (r *Repo) UpsertPolicy(ctx context.Context, p Policy) error {
	_, err := r.pool.Exec(ctx, `
		insert into gate_model_policy (model_code, approve, fen_per_unit, require_council, updated_at)
		values ($1,$2,$3,$4, now())
		on conflict (model_code) do update set approve = excluded.approve,
			fen_per_unit = excluded.fen_per_unit, require_council = excluded.require_council,
			updated_at = now()`, p.ModelCode, p.Approve, p.FenPerUnit, p.RequireCouncil)
	return err
}

// DeletePolicy 删掉一个模型的策略（回到全部默认）。
func (r *Repo) DeletePolicy(ctx context.Context, modelCode string) error {
	_, err := r.pool.Exec(ctx, `delete from gate_model_policy where model_code = $1`, modelCode)
	return err
}
