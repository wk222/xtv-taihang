package transport

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/li904338203/xtv/backend/internal/canvas/repo"
	"github.com/li904338203/xtv/backend/internal/transport/httpx"
)

// 系列（连续剧，迁移 09005）：系列 = 文件夹，一集 = 文件夹里的一个项目。

func (h *Handler) mountSeries(r chi.Router) {
	r.Get("/series/{folderId}", h.getSeries)
	r.Put("/series/{folderId}", h.updateSeries)
	r.Put("/series/{folderId}/characters", h.replaceSeriesCharacters)
	r.Put("/projects/{projectId}/episode", h.setEpisodeNo)
}

type seriesCharacterDTO struct {
	ID          string   `json:"id,omitempty"`
	Name        string   `json:"name"`
	Appearance  string   `json:"appearance"`
	Voice       string   `json:"voice"`
	Note        string   `json:"note"`
	RefMediaIDs []string `json:"refMediaIds"`
}

type seriesEpisodeDTO struct {
	ID                  string  `json:"id"`
	Name                string  `json:"name"`
	EpisodeNo           *int    `json:"episodeNo"`
	DisplayCoverMediaID *string `json:"displayCoverMediaId"`
	UpdatedAt           string  `json:"updatedAt"`
}

type seriesResp struct {
	FolderID   string               `json:"folderId"`
	Name       string               `json:"name"`
	IsSeries   bool                 `json:"isSeries"`
	Logline    string               `json:"logline"`
	Bible      string               `json:"bible"`
	Memory     string               `json:"memory"`
	Characters []seriesCharacterDTO `json:"characters"`
	Episodes   []seriesEpisodeDTO   `json:"episodes"`
}

func toSeriesResp(s repo.Series) seriesResp {
	out := seriesResp{
		FolderID: idStr(s.FolderID), Name: s.Name, IsSeries: s.IsSeries,
		Logline: s.Logline, Bible: s.Bible, Memory: s.Memory,
		Characters: make([]seriesCharacterDTO, 0, len(s.Characters)),
		Episodes:   make([]seriesEpisodeDTO, 0, len(s.Episodes)),
	}
	for _, c := range s.Characters {
		refs := c.RefMediaIDs
		if refs == nil {
			refs = []string{}
		}
		out.Characters = append(out.Characters, seriesCharacterDTO{
			ID: idStr(c.ID), Name: c.Name, Appearance: c.Appearance, Voice: c.Voice, Note: c.Note, RefMediaIDs: refs})
	}
	for _, e := range s.Episodes {
		d := seriesEpisodeDTO{ID: idStr(e.ID), Name: e.Name, EpisodeNo: e.EpisodeNo,
			UpdatedAt: e.UpdatedAt.UTC().Format(time.RFC3339)}
		if e.DisplayCover != 0 {
			c := idStr(e.DisplayCover)
			d.DisplayCoverMediaID = &c
		}
		out.Episodes = append(out.Episodes, d)
	}
	return out
}

func (h *Handler) getSeries(w http.ResponseWriter, r *http.Request) {
	ws, _, ok := h.ctx(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "folderId")
	if !ok {
		return
	}
	s, err := h.svc.GetSeries(r.Context(), ws.WorkspaceID, id, ws.Role)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, toSeriesResp(s))
}

func (h *Handler) updateSeries(w http.ResponseWriter, r *http.Request) {
	ws, _, ok := h.ctx(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "folderId")
	if !ok {
		return
	}
	var req struct {
		IsSeries *bool   `json:"isSeries"`
		Logline  *string `json:"logline"`
		Bible    *string `json:"bible"`
		Memory   *string `json:"memory"`
	}
	if !decode(w, r, &req) {
		return
	}
	patch := repo.SeriesPatch{IsSeries: req.IsSeries, Logline: req.Logline, Bible: req.Bible, Memory: req.Memory}
	if err := h.svc.UpdateSeries(r.Context(), ws.WorkspaceID, id, ws.Role, patch); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	h.getSeries(w, r)
}

func (h *Handler) replaceSeriesCharacters(w http.ResponseWriter, r *http.Request) {
	ws, _, ok := h.ctx(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "folderId")
	if !ok {
		return
	}
	var req struct {
		Characters []seriesCharacterDTO `json:"characters"`
	}
	if !decode(w, r, &req) {
		return
	}
	chars := make([]repo.SeriesCharacter, 0, len(req.Characters))
	for _, c := range req.Characters {
		chars = append(chars, repo.SeriesCharacter{Name: c.Name, Appearance: c.Appearance, Voice: c.Voice,
			Note: c.Note, RefMediaIDs: c.RefMediaIDs})
	}
	if err := h.svc.ReplaceSeriesCharacters(r.Context(), ws.WorkspaceID, id, ws.Role, chars); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	h.getSeries(w, r)
}

func (h *Handler) setEpisodeNo(w http.ResponseWriter, r *http.Request) {
	ws, _, ok := h.ctx(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, "projectId")
	if !ok {
		return
	}
	var req struct {
		EpisodeNo *int `json:"episodeNo"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := h.svc.SetEpisodeNo(r.Context(), ws.WorkspaceID, id, ws.Role, req.EpisodeNo); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
