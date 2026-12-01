package repo

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// 系列（连续剧，迁移 09005）：系列 = 文件夹，一集 = 文件夹里的一个项目。
// 设定存在 folder 的四个列里，角色卡在 series_character。

// SeriesCharacter 是系列的一张角色卡。
type SeriesCharacter struct {
	ID         int64
	Name       string
	Appearance string
	Voice      string
	Note       string
	// RefMediaIDs 是参考图的媒体 ID（十进制字符串）。
	RefMediaIDs []string
	Sort        int
}

// SeriesEpisode 是系列里的一集（文件夹里的一个活动项目）。
type SeriesEpisode struct {
	ID           int64
	Name         string
	EpisodeNo    *int
	DisplayCover int64
	UpdatedAt    time.Time
}

// Series 是一个系列的完整视图。
type Series struct {
	FolderID   int64
	Name       string
	IsSeries   bool
	Logline    string
	Bible      string
	Memory     string
	Characters []SeriesCharacter
	Episodes   []SeriesEpisode
}

// SeriesPatch 是对系列设定的局部更新：nil = 不改。
type SeriesPatch struct {
	IsSeries *bool
	Logline  *string
	Bible    *string
	Memory   *string
}

func (r *Repo) seriesHeader(ctx context.Context, ws, folderID int64) (Series, error) {
	s := Series{FolderID: folderID}
	err := r.pool.QueryRow(ctx, `
		select name, is_series, logline, bible, memory
		from folder where id = $1 and workspace_id = $2`, folderID, ws).
		Scan(&s.Name, &s.IsSeries, &s.Logline, &s.Bible, &s.Memory)
	if errors.Is(err, pgx.ErrNoRows) {
		return Series{}, ErrNotFound
	}
	return s, err
}

func (r *Repo) seriesCharacters(ctx context.Context, ws, folderID int64) ([]SeriesCharacter, error) {
	rows, err := r.pool.Query(ctx, `
		select id, name, appearance, voice, note, ref_media_ids, sort
		from series_character where folder_id = $1 and workspace_id = $2
		order by sort, created_at, id`, folderID, ws)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SeriesCharacter{}
	for rows.Next() {
		var c SeriesCharacter
		var refs []byte
		if err := rows.Scan(&c.ID, &c.Name, &c.Appearance, &c.Voice, &c.Note, &refs, &c.Sort); err != nil {
			return nil, err
		}
		c.RefMediaIDs = []string{}
		_ = json.Unmarshal(refs, &c.RefMediaIDs)
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetSeries 取系列的设定、角色卡与分集列表。不是系列的文件夹也能取（IsSeries=false），
// 前端据此显示「设为系列」。
func (r *Repo) GetSeries(ctx context.Context, ws, folderID int64) (Series, error) {
	s, err := r.seriesHeader(ctx, ws, folderID)
	if err != nil {
		return Series{}, err
	}
	if s.Characters, err = r.seriesCharacters(ctx, ws, folderID); err != nil {
		return Series{}, err
	}
	rows, err := r.pool.Query(ctx, `
		select id, name, episode_no,
		       coalesce(project_display_cover(id, cover_media_id, inherited_cover_media_id), 0),
		       updated_at
		from project
		where folder_id = $1 and workspace_id = $2 and status = 'active'
		order by episode_no nulls last, created_at, id`, folderID, ws)
	if err != nil {
		return Series{}, err
	}
	defer rows.Close()
	s.Episodes = []SeriesEpisode{}
	for rows.Next() {
		var e SeriesEpisode
		if err := rows.Scan(&e.ID, &e.Name, &e.EpisodeNo, &e.DisplayCover, &e.UpdatedAt); err != nil {
			return Series{}, err
		}
		s.Episodes = append(s.Episodes, e)
	}
	return s, rows.Err()
}

// UpdateSeries 局部更新系列设定。
func (r *Repo) UpdateSeries(ctx context.Context, ws, folderID int64, p SeriesPatch) error {
	tag, err := r.pool.Exec(ctx, `
		update folder set
		  is_series = coalesce($3, is_series),
		  logline   = coalesce($4, logline),
		  bible     = coalesce($5, bible),
		  memory    = coalesce($6, memory),
		  updated_at = now()
		where id = $1 and workspace_id = $2`,
		folderID, ws, p.IsSeries, p.Logline, p.Bible, p.Memory)
	return affected(tag, err)
}

// ReplaceCharacters 整体替换系列的角色卡（一个系列几个到几十张，整表替换比逐条增删简单且不会漂）。
// ID 为 0 的由 newID 分配；同一次提交里重名返回 ErrDuplicate。
func (r *Repo) ReplaceCharacters(ctx context.Context, ws, folderID int64, newID func() int64,
	chars []SeriesCharacter) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var one int
	if err := tx.QueryRow(ctx,
		`select 1 from folder where id = $1 and workspace_id = $2 for update`, folderID, ws).Scan(&one); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if _, err := tx.Exec(ctx,
		`delete from series_character where folder_id = $1 and workspace_id = $2`, folderID, ws); err != nil {
		return err
	}
	for i, c := range chars {
		id := c.ID
		if id == 0 {
			id = newID()
		}
		refs := c.RefMediaIDs
		if refs == nil {
			refs = []string{}
		}
		refJSON, err := json.Marshal(refs)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			insert into series_character
			  (id, workspace_id, folder_id, name, appearance, voice, note, ref_media_ids, sort)
			values ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			id, ws, folderID, c.Name, c.Appearance, c.Voice, c.Note, refJSON, i); err != nil {
			return mapDuplicate(err)
		}
	}
	return tx.Commit(ctx)
}

// SetEpisodeNo 设置 / 清除项目的集号（nil = 清除）。
func (r *Repo) SetEpisodeNo(ctx context.Context, ws, projectID int64, no *int) error {
	tag, err := r.pool.Exec(ctx, `
		update project set episode_no = $3, updated_at = now()
		where id = $1 and workspace_id = $2 and status = 'active'`, projectID, ws, no)
	return affected(tag, err)
}

// ProjectSeries 是某个项目所属系列的上下文（给智能体读）。
type ProjectSeries struct {
	Series
	// EpisodeNo 是这个项目的集号；nil = 没有集号。
	EpisodeNo *int
}

// SeriesOfProject 取项目所在文件夹的系列设定（不含分集列表）。项目不在文件夹、
// 文件夹不是系列时返回 ok=false。
func (r *Repo) SeriesOfProject(ctx context.Context, ws, projectID int64) (ProjectSeries, bool, error) {
	var folderID int64
	var no *int
	err := r.pool.QueryRow(ctx, `
		select coalesce(folder_id, 0), episode_no from project
		where id = $1 and workspace_id = $2`, projectID, ws).Scan(&folderID, &no)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProjectSeries{}, false, ErrNotFound
	}
	if err != nil {
		return ProjectSeries{}, false, err
	}
	if folderID == 0 {
		return ProjectSeries{}, false, nil
	}
	s, err := r.seriesHeader(ctx, ws, folderID)
	if err != nil {
		return ProjectSeries{}, false, err
	}
	if !s.IsSeries {
		return ProjectSeries{}, false, nil
	}
	if s.Characters, err = r.seriesCharacters(ctx, ws, folderID); err != nil {
		return ProjectSeries{}, false, err
	}
	return ProjectSeries{Series: s, EpisodeNo: no}, true, nil
}

// ProjectFolderID 取项目所在的文件夹（0 = 未分类）。
func (r *Repo) ProjectFolderID(ctx context.Context, ws, projectID int64) (int64, error) {
	var folderID int64
	err := r.pool.QueryRow(ctx, `
		select coalesce(folder_id, 0) from project
		where id = $1 and workspace_id = $2 and status = 'active'`, projectID, ws).Scan(&folderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return folderID, err
}

// MoveProjectToFolder 把项目放进文件夹（不动 version：同 UpdateMeta，改归属不该让开着的画布撞版本）。
func (r *Repo) MoveProjectToFolder(ctx context.Context, ws, projectID, folderID int64) error {
	tag, err := r.pool.Exec(ctx, `
		update project set folder_id = $3, updated_at = now()
		where id = $1 and workspace_id = $2 and status = 'active'`, projectID, ws, folderID)
	return affected(tag, err)
}

// FolderIDByName 按名字找文件夹（工作区内名字唯一）；没有返回 0。
func (r *Repo) FolderIDByName(ctx context.Context, ws int64, name string) (int64, error) {
	var id int64
	err := r.pool.QueryRow(ctx,
		`select id from folder where workspace_id = $1 and name = $2`, ws, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// ListSeriesCharacters 取系列的角色卡。
func (r *Repo) ListSeriesCharacters(ctx context.Context, ws, folderID int64) ([]SeriesCharacter, error) {
	return r.seriesCharacters(ctx, ws, folderID)
}

// IDString 把 int64 ID 转成对外的字符串。
func IDString(id int64) string { return strconv.FormatInt(id, 10) }

// SeriesMediaReferences 返回把该媒体当角色参考图的系列角色 ID（媒体删除保护 / 回收器用，计算式：当场查表）。
// ⚠️ 不按工作区过滤：删除保护要看全库（见 media/app/references.go）。
func (r *Repo) SeriesMediaReferences(ctx context.Context, mediaID int64) ([]int64, error) {
	ref, err := json.Marshal([]string{strconv.FormatInt(mediaID, 10)})
	if err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, `select id from series_character where ref_media_ids @> $1::jsonb order by id`, string(ref))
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
