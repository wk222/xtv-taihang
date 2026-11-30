package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/li904338203/xtv/backend/internal/agent/app"
	"github.com/li904338203/xtv/backend/internal/agent/domain"
	collab "github.com/li904338203/xtv/backend/internal/collaboration/domain"
	workflowdomain "github.com/li904338203/xtv/backend/internal/workflow/domain"
)

// ValidateCanvas 是 validate_canvas 工具（缺口 B：建图确定性校验）。
type ValidateCanvas struct {
	Canvas app.Canvas
}

func (ValidateCanvas) Name() domain.ToolName { return domain.ToolValidateCanvas }
func (ValidateCanvas) Paid() bool            { return false }
func (ValidateCanvas) Action() collab.Action { return collab.ActionView }

func (ValidateCanvas) Description() string {
	return "对当前画布做确定性工作流校验：检查视频节点上游是否有评审会（taihang_council）连线、" +
		"首尾帧图片是否接齐、params.duration 与模型上限是否一致、多镜头视频是否全部连入 smartcut 时间线。" +
		"在 canvas_apply 建图后、调用 generate 提交前必须运行一次。"
}

func (ValidateCanvas) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)
}

func (t ValidateCanvas) Run(ctx context.Context, rc RunContext, args json.RawMessage) (ToolResult, error) {
	if rc.State != domain.StateExecuting {
		return ToolResult{}, fmt.Errorf("validate_canvas 只能在执行阶段使用（当前 %s）", rc.State)
	}
	var unused struct{}
	if err := ptDecode(args, &unused, false); err != nil {
		return ToolResult{}, err
	}
	if t.Canvas == nil {
		return ToolResult{}, fmt.Errorf("画布服务未接入")
	}
	view, err := t.Canvas.Read(ctx, rc.WorkspaceID, rc.ProjectID)
	if err != nil {
		return ToolResult{}, fmt.Errorf("读取画布失败：%w", err)
	}
	rep := workflowdomain.ValidateCanvasWorkflow(view.CanvasData)
	b := ptJSON(rep)
	return ToolResult{
		Content: b,
		Display: ptJSON(map[string]any{
			"ok":         rep.OK,
			"errorCount": len(rep.Errors),
			"warnCount":  len(rep.Warnings),
		}),
	}, nil
}

var _ app.Tool = ValidateCanvas{}
