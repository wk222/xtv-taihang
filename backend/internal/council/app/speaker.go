package app

import (
	"context"

	"github.com/li904338203/tabtv/backend/internal/council/engine"
)

// TextCompleter 是「同步调一次文本模型」的口（provider 域的 HTTPProvider 满足，见 adapters.go）。
// 返回的错误必须已经是给用户看的（usererr 包过）：评审会会把它原样写进失败原因。
type TextCompleter interface {
	CompleteText(ctx context.Context, modelCode, system, user, operation string) (string, error)
}

// operationLog 是发言调用记进上游请求日志时的操作名，设置 → 调用日志里按它能筛出评审会的请求。
const operationLog = "council"

// TextModelSpeaker 让 tabtv 自己的文本模型来发言（默认的发言人）。
// 每次发言都是独立的一问一答，角色靠系统指令区分；换成有会话记忆的发言人（AgentGo）时，
// 只要换一个 engine.Speaker 的实现，引擎不动。
type TextModelSpeaker struct{ C TextCompleter }

var _ engine.Speaker = TextModelSpeaker{}

func (t TextModelSpeaker) Speak(ctx context.Context, req engine.SpeakRequest) (string, error) {
	return t.C.CompleteText(ctx, req.Model, req.System, req.User, operationLog)
}
