package transport

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	collabdomain "github.com/li904338203/xtv/backend/internal/collaboration/domain"
	collabtransport "github.com/li904338203/xtv/backend/internal/collaboration/transport"
	qcapp "github.com/li904338203/xtv/backend/internal/qc/app"
	"github.com/li904338203/xtv/backend/internal/transport/errcode"
	"github.com/li904338203/xtv/backend/internal/transport/httpx"
)

type Handler struct {
	svc    *qcapp.Service
	userID func(r *http.Request) int64
}

func NewHandler(svc *qcapp.Service, userID func(r *http.Request) int64) *Handler {
	return &Handler{svc: svc, userID: userID}
}

func (h *Handler) Mount(r chi.Router, requireUser, requireWorkspace func(http.Handler) http.Handler) {
	r.Group(func(r chi.Router) {
		r.Use(requireUser)
		r.Use(requireWorkspace)
		r.Get("/generations/{generationID}/qc", h.detail)
		// 视觉质检可能调用付费模型，与发起生成同一档权限；approve/reject 只是人工记录，不触发上游调用。
		r.With(collabtransport.RequireAction(collabdomain.ActionGenerate)).
			Post("/generations/{generationID}/qc/inspect", h.inspect)
		r.Post("/generations/{generationID}/qc/approve", h.approve)
		r.Post("/generations/{generationID}/qc/reject", h.reject)
	})
}

func (h *Handler) detail(w http.ResponseWriter, r *http.Request) {
	ws, genID, ok := parseCtx(w, r)
	if !ok {
		return
	}
	rep, err := h.svc.Detail(r.Context(), ws, genID)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, rep)
}

func (h *Handler) inspect(w http.ResponseWriter, r *http.Request) {
	ws, genID, ok := parseCtx(w, r)
	if !ok {
		return
	}
	var body struct {
		VisionModel string `json:"visionModel"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	rep, err := h.svc.Inspect(r.Context(), ws, genID, h.userID(r), body.VisionModel)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, rep)
}

func (h *Handler) approve(w http.ResponseWriter, r *http.Request) {
	ws, genID, ok := parseCtx(w, r)
	if !ok {
		return
	}
	var body struct {
		OutputIndex int    `json:"outputIndex"`
		Note        string `json:"note"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	res, err := h.svc.Approve(r.Context(), ws, genID, body.OutputIndex, h.userID(r), body.Note)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

func (h *Handler) reject(w http.ResponseWriter, r *http.Request) {
	ws, genID, ok := parseCtx(w, r)
	if !ok {
		return
	}
	var body struct {
		OutputIndex int    `json:"outputIndex"`
		Note        string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.Fail(w, r, httpx.Errf(errcode.InvalidArgument, "请求体必须是合法 JSON"))
		return
	}
	res, err := h.svc.Reject(r.Context(), ws, genID, body.OutputIndex, h.userID(r), body.Note)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

func parseCtx(w http.ResponseWriter, r *http.Request) (int64, int64, bool) {
	ws, ok := collabtransport.WorkspaceFrom(r.Context())
	if !ok {
		httpx.Fail(w, r, httpx.Err(errcode.PermissionDenied))
		return 0, 0, false
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "generationID"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Fail(w, r, httpx.Errf(errcode.InvalidArgument, "generationID 非法"))
		return 0, 0, false
	}
	return ws.WorkspaceID, id, true
}
