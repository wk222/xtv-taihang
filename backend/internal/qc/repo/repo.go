package repo

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/li904338203/xtv/backend/internal/qc/domain"
)

var ErrNotFound = errors.New("质检记录不存在")

type Repo struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

func (r *Repo) UpsertBatch(ctx context.Context, recs []domain.Record) error {
	if len(recs) == 0 {
		return nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, rec := range recs {
		mi, _ := json.Marshal(nonNilMachineIssues(rec.MachineIssues))
		vi, _ := json.Marshal(nonNilStrings(rec.VisionIssues))
		_, err := tx.Exec(ctx, `
			insert into qc_record (
				id, workspace_id, generation_id, output_index, media_id,
				sheet_media_id, probe_duration_ms, probe_width, probe_height,
				machine_ok, machine_issues, vision_score, vision_verdict, vision_summary, vision_issues,
				recommended, human_decision, human_note, decided_by, decided_at, created_at, updated_at
			) values (
				$1,$2,$3,$4,$5,
				$6,$7,$8,$9,
				$10,$11,$12,$13,$14,$15,
				$16,$17,$18,$19,$20,$21,$22
			)
			on conflict (generation_id, output_index) do update set
				media_id          = excluded.media_id,
				sheet_media_id = excluded.sheet_media_id,
				probe_duration_ms = excluded.probe_duration_ms,
				probe_width       = excluded.probe_width,
				probe_height      = excluded.probe_height,
				machine_ok        = excluded.machine_ok,
				machine_issues    = excluded.machine_issues,
				vision_score      = excluded.vision_score,
				vision_verdict    = excluded.vision_verdict,
				vision_summary    = excluded.vision_summary,
				vision_issues     = excluded.vision_issues,
				recommended       = excluded.recommended,
				updated_at        = excluded.updated_at
		`,
			rec.ID, rec.WorkspaceID, rec.GenerationID, rec.OutputIndex, rec.MediaID,
			rec.SheetMediaID, rec.ProbeDurationMS, rec.ProbeWidth, rec.ProbeHeight,
			rec.MachineOK, mi, rec.VisionScore, rec.VisionVerdict, rec.VisionSummary, vi,
			rec.Recommended, rec.HumanDecision, rec.HumanNote, rec.DecidedBy, rec.DecidedAt, rec.CreatedAt, rec.UpdatedAt,
		)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (r *Repo) ListByGeneration(ctx context.Context, workspaceID, generationID int64) ([]domain.Record, error) {
	rows, err := r.pool.Query(ctx, `
		select id, workspace_id, generation_id, output_index, media_id,
			sheet_media_id, probe_duration_ms, probe_width, probe_height,
			machine_ok, machine_issues, vision_score, vision_verdict, vision_summary, vision_issues,
			recommended, human_decision, human_note, decided_by, decided_at, created_at, updated_at
		from qc_record
		where workspace_id = $1 and generation_id = $2
		order by output_index asc
	`, workspaceID, generationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Record
	for rows.Next() {
		var rec domain.Record
		var miRaw, viRaw []byte
		if err := rows.Scan(
			&rec.ID, &rec.WorkspaceID, &rec.GenerationID, &rec.OutputIndex, &rec.MediaID,
			&rec.SheetMediaID, &rec.ProbeDurationMS, &rec.ProbeWidth, &rec.ProbeHeight,
			&rec.MachineOK, &miRaw, &rec.VisionScore, &rec.VisionVerdict, &rec.VisionSummary, &viRaw,
			&rec.Recommended, &rec.HumanDecision, &rec.HumanNote, &rec.DecidedBy, &rec.DecidedAt, &rec.CreatedAt, &rec.UpdatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(miRaw, &rec.MachineIssues)
		_ = json.Unmarshal(viRaw, &rec.VisionIssues)
		rec.MachineIssues = nonNilMachineIssues(rec.MachineIssues)
		rec.VisionIssues = nonNilStrings(rec.VisionIssues)
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (r *Repo) SetDecision(ctx context.Context, workspaceID, generationID int64, outputIndex int,
	decision, note string, userID int64, now time.Time) (domain.Record, error) {
	var rec domain.Record
	var miRaw, viRaw []byte
	err := r.pool.QueryRow(ctx, `
		update qc_record
		set human_decision = $4, human_note = $5, decided_by = $6, decided_at = $7, updated_at = $7
		where workspace_id = $1 and generation_id = $2 and output_index = $3
		returning id, workspace_id, generation_id, output_index, media_id,
			sheet_media_id, probe_duration_ms, probe_width, probe_height,
			machine_ok, machine_issues, vision_score, vision_verdict, vision_summary, vision_issues,
			recommended, human_decision, human_note, decided_by, decided_at, created_at, updated_at
	`, workspaceID, generationID, outputIndex, decision, note, userID, now).Scan(
		&rec.ID, &rec.WorkspaceID, &rec.GenerationID, &rec.OutputIndex, &rec.MediaID,
		&rec.SheetMediaID, &rec.ProbeDurationMS, &rec.ProbeWidth, &rec.ProbeHeight,
		&rec.MachineOK, &miRaw, &rec.VisionScore, &rec.VisionVerdict, &rec.VisionSummary, &viRaw,
		&rec.Recommended, &rec.HumanDecision, &rec.HumanNote, &rec.DecidedBy, &rec.DecidedAt, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Record{}, ErrNotFound
	}
	if err != nil {
		return domain.Record{}, err
	}
	_ = json.Unmarshal(miRaw, &rec.MachineIssues)
	_ = json.Unmarshal(viRaw, &rec.VisionIssues)
	rec.MachineIssues = nonNilMachineIssues(rec.MachineIssues)
	rec.VisionIssues = nonNilStrings(rec.VisionIssues)
	return rec, nil
}

// MediaReferences 实现媒体的计算式引用保护（P14-03）：删除与回收前当场查这张表，
// 还在被质检记录指着的联系表删不掉也收不走。
func (r *Repo) MediaReferences(ctx context.Context, mediaID int64) ([]int64, error) {
	rows, err := r.pool.Query(ctx, `
		select generation_id from qc_record where sheet_media_id = $1
	`, mediaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func nonNilMachineIssues(v []domain.MachineIssue) []domain.MachineIssue {
	if v == nil {
		return []domain.MachineIssue{}
	}
	return v
}

func nonNilStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}
