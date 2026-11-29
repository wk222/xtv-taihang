package repo

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// 【太行二开】付费闸门要用的生成域查询。独立成文件，不改上游文件的结构，合并上游时不冲突。

// FindLiveByContentHash 找同一工作区里、同内容、正在「等待批准 / 排队 / 运行」的那一个任务。
func (r *Repo) FindLiveByContentHash(ctx context.Context, workspaceID int64, hash string) (Generation, error) {
	return scanOne(r.pool.QueryRow(ctx, selectCols+`
		from generation
		where workspace_id = $1 and content_hash = $2
		  and status in ('awaiting_approval','queued','running')
		order by id desc limit 1`, workspaceID, hash))
}

// LatestSuccessByContentHash 同内容最近一次成功的任务 ID（没有则 0）。
// 供批准时提示"这个内容以前已经成功过一次，是不是在重复花钱"。
func (r *Repo) LatestSuccessByContentHash(ctx context.Context, workspaceID int64, hash string) (int64, error) {
	var id int64
	err := r.pool.QueryRow(ctx, `
		select id from generation
		where workspace_id = $1 and content_hash = $2 and status = 'success'
		order by id desc limit 1`, workspaceID, hash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// GetForUpdateInTx 在事务里锁住这一行再读（批准、驳回都要在锁内判断状态）。
func (r *Repo) GetForUpdateInTx(ctx context.Context, tx pgx.Tx, workspaceID, id int64) (Generation, error) {
	return scanOne(tx.QueryRow(ctx, selectCols+`
		from generation where id = $1 and workspace_id = $2 for update`, id, workspaceID))
}

// ReleaseApprovedInTx 批准：awaiting_approval → queued，同时写下死线（受理时没有死线，从批准这一刻起算）。
//
// ⚠️ 带状态条件（CAS）：返回 false 表示它已经不在等待批准了（被驳回、过期、取消），调用方整体回滚。
func (r *Repo) ReleaseApprovedInTx(ctx context.Context, tx pgx.Tx, id int64, deadline time.Time) (bool, error) {
	tag, err := tx.Exec(ctx, `
		update generation set status = 'queued', deadline_at = $2, updated_at = now()
		where id = $1 and status = 'awaiting_approval'`, id, deadline)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}
