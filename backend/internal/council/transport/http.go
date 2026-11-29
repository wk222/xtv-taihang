// Package transport 暴露评审会的接口：一个任务的评审记录（每一轮的机检、每位评审的裁决、修改员的新稿、结论），
// 以及按评审记录号取同一份记录（审批卡上只带记录号）。
//
// 【太行二开】设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §6、§15。
// 开会本身不走这里：选评审会模型再点生成，走生成域现成的受理接口。
package transport

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	collabtransport "github.com/li904338203/tabtv/backend/internal/collaboration/transport"
	councilapp "github.com/li904338203/tabtv/backend/internal/council/app"
	"github.com/li904338203/tabtv/backend/internal/transport/errcode"
	"github.com/li904338203/tabtv/backend/internal/transport/httpx"
)

type Handler struct{ svc *councilapp.Service }

func NewHandler(svc *councilapp.Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) Mount(r chi.Router, requireUser, requireWorkspace func(http.Handler) http.Handler) {
	r.Group(func(r chi.Router) {
		r.Use(requireUser)
		r.Use(requireWorkspace)
		r.Get("/generations/{generationID}/council", h.detail)
		r.Get("/council/runs/{runID}", h.run)
	})
}

// run 按评审记录号取：审批卡上闸门记着的是「哪一场会评审过这段提示词」，而不是评审会任务的号。
func (h *Handler) run(w http.ResponseWriter, r *http.Request) {
	ws, ok := collabtransport.WorkspaceFrom(r.Context())
	if !ok {
		httpx.Fail(w, r, httpx.Err(errcode.PermissionDenied))
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "runID"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Fail(w, r, httpx.Errf(errcode.InvalidArgument, "runID 非法"))
		return
	}
	run, err := h.svc.DetailByRun(r.Context(), ws.WorkspaceID, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, run)
}

func (h *Handler) detail(w http.ResponseWriter, r *http.Request) {
	ws, ok := collabtransport.WorkspaceFrom(r.Context())
	if !ok {
		httpx.Fail(w, r, httpx.Err(errcode.PermissionDenied))
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "generationID"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Fail(w, r, httpx.Errf(errcode.InvalidArgument, "generationID 非法"))
		return
	}
	run, err := h.svc.Detail(r.Context(), ws.WorkspaceID, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, run)
}
