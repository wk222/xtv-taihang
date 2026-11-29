// Package transport 暴露付费闸门的接口（待批准、详情、批准、驳回、账本、策略）。
//
// 【太行二开】设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §5.6。
//
// ⚠️ 批准接口**不暴露给内置 Agent 的工具**：Agent 可以发起生成、也可以拿到"等待批准"的结果，
// 但"花钱的决定"只能由人在界面上做 —— 这条边界靠"不登记工具"保证，加新工具时不要把批准接口接进去。
package transport

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	collabdomain "github.com/li904338203/tabtv/backend/internal/collaboration/domain"
	collabtransport "github.com/li904338203/tabtv/backend/internal/collaboration/transport"
	gateapp "github.com/li904338203/tabtv/backend/internal/gate/app"
	"github.com/li904338203/tabtv/backend/internal/transport/errcode"
	"github.com/li904338203/tabtv/backend/internal/transport/httpx"
)

type Handler struct{ svc *gateapp.Service }

func NewHandler(svc *gateapp.Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) Mount(r chi.Router, requireUser, requireWorkspace func(http.Handler) http.Handler,
	userIDOf func(*http.Request) int64) {
	r.Group(func(r chi.Router) {
		r.Use(requireUser)
		r.Use(requireWorkspace)
		r.Get("/gate/pending", h.pending)
		r.Get("/gate/ledger", h.ledger)
		r.Get("/gate/config", h.config)
		r.Put("/gate/policies/{modelCode}", h.setPolicy)
		r.Delete("/gate/policies/{modelCode}", h.deletePolicy)
		r.Get("/generations/{generationID}/gate", h.detail)
		// ⚠️ 批准是**花钱**的决定，显式要 generate（与 POST /generations 同一档）；
		// 驳回只是停掉一个还没花钱的任务，按默认的 edit 即可。
		r.With(collabtransport.RequireAction(collabdomain.ActionGenerate)).
			Post("/generations/{generationID}/approve", h.approve(userIDOf))
		r.Post("/generations/{generationID}/reject", h.reject(userIDOf))
	})
}

func workspaceID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	ws, ok := collabtransport.WorkspaceFrom(r.Context())
	if !ok {
		httpx.Fail(w, r, httpx.Err(errcode.PermissionDenied))
		return 0, false
	}
	return ws.WorkspaceID, true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "generationID"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Fail(w, r, httpx.Errf(errcode.InvalidArgument, "generationID 非法"))
		return 0, false
	}
	return id, true
}

func (h *Handler) pending(w http.ResponseWriter, r *http.Request) {
	ws, ok := workspaceID(w, r)
	if !ok {
		return
	}
	items, sum, err := h.svc.Pending(r.Context(), ws)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "summary": sum})
}

func (h *Handler) ledger(w http.ResponseWriter, r *http.Request) {
	ws, ok := workspaceID(w, r)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, next, sum, err := h.svc.Ledger(r.Context(), ws, limit, r.URL.Query().Get("cursor"))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var nextCursor *string
	if next != "" {
		nextCursor = &next
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"items": items, "nextCursor": nextCursor, "hasMore": next != "", "summary": sum,
	})
}

func (h *Handler) config(w http.ResponseWriter, r *http.Request) {
	if _, ok := workspaceID(w, r); !ok {
		return
	}
	cfg, err := h.svc.ConfigView(r.Context())
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, cfg)
}

func (h *Handler) setPolicy(w http.ResponseWriter, r *http.Request) {
	if _, ok := workspaceID(w, r); !ok {
		return
	}
	var req gateapp.PolicyInput
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.Fail(w, r, httpx.Errf(errcode.InvalidJSON, "请求体不是合法 JSON"))
		return
	}
	out, err := h.svc.SetPolicy(r.Context(), chi.URLParam(r, "modelCode"), req)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) deletePolicy(w http.ResponseWriter, r *http.Request) {
	if _, ok := workspaceID(w, r); !ok {
		return
	}
	if err := h.svc.DeletePolicy(r.Context(), chi.URLParam(r, "modelCode")); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) detail(w http.ResponseWriter, r *http.Request) {
	ws, ok := workspaceID(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rec, sum, err := h.svc.Detail(r.Context(), ws, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"record": rec, "summary": sum})
}

func (h *Handler) approve(userIDOf func(*http.Request) int64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, ok := workspaceID(w, r)
		if !ok {
			return
		}
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		var req struct {
			ContentHash string   `json:"contentHash"`
			Overrides   []string `json:"overrides"`
			Note        string   `json:"note"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			httpx.Fail(w, r, httpx.Errf(errcode.InvalidJSON, "请求体不是合法 JSON"))
			return
		}
		if req.ContentHash == "" {
			httpx.Fail(w, r, httpx.Errf(errcode.InvalidArgument, "缺少 contentHash：批准的必须是界面上看到的那一份"))
			return
		}
		rec, err := h.svc.Approve(r.Context(), gateapp.ApproveInput{
			WorkspaceID: ws, GenerationID: id, UserID: userIDOf(r),
			ContentHash: req.ContentHash, Overrides: req.Overrides, Note: req.Note,
		})
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, rec)
	}
}

func (h *Handler) reject(userIDOf func(*http.Request) int64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, ok := workspaceID(w, r)
		if !ok {
			return
		}
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		var req struct {
			Note string `json:"note"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req) // 备注可有可无：空体也能驳回
		rec, err := h.svc.Reject(r.Context(), ws, id, userIDOf(r), req.Note)
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, rec)
	}
}
