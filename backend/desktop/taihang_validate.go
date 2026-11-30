package desktop

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	canvasapp "github.com/li904338203/xtv/backend/internal/canvas/app"
	collab "github.com/li904338203/xtv/backend/internal/collaboration/domain"
	collabtransport "github.com/li904338203/xtv/backend/internal/collaboration/transport"
	"github.com/li904338203/xtv/backend/internal/transport/errcode"
	"github.com/li904338203/xtv/backend/internal/transport/httpx"
	workflowdomain "github.com/li904338203/xtv/backend/internal/workflow/domain"
)

// 【太行二开】建图确定性校验只读接口（缺口 B）。
func mountCanvasValidate(r chi.Router, canvas *canvasapp.Service,
	requireUser, requireWorkspace func(http.Handler) http.Handler) {
	r.Group(func(r chi.Router) {
		r.Use(requireUser, requireWorkspace)
		r.Get("/projects/{projectID}/validate-canvas", func(w http.ResponseWriter, r *http.Request) {
			ws, ok := collabtransport.WorkspaceFrom(r.Context())
			if !ok {
				httpx.Fail(w, r, httpx.Err(errcode.PermissionDenied))
				return
			}
			pid, err := strconv.ParseInt(chi.URLParam(r, "projectID"), 10, 64)
			if err != nil || pid <= 0 {
				httpx.Fail(w, r, httpx.Errf(errcode.InvalidArgument, "projectID 非法"))
				return
			}
			p, err := canvas.Get(r.Context(), ws.WorkspaceID, pid, collab.RoleViewer)
			if err != nil {
				httpx.Fail(w, r, err)
				return
			}
			rep := workflowdomain.ValidateCanvasWorkflow(p.CanvasData)
			httpx.JSON(w, http.StatusOK, rep)
		})
	})
}
