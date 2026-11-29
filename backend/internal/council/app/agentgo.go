package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/li904338203/tabtv/backend/internal/council/domain"
	"github.com/li904338203/tabtv/backend/internal/council/engine"
	"github.com/li904338203/tabtv/backend/internal/platform/settings"
	"github.com/li904338203/tabtv/backend/internal/platform/usererr"
	"github.com/li904338203/tabtv/backend/internal/provider/transport"
)

// 【太行二开】AgentGo 发言人（混合方案的第二步，设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §17）。
//
// 评审会的引擎只认 engine.Speaker：一次发言 = 一问一答。默认的发言人（speaker.go）每次都是全新的一问一答；
// 这里的发言人把每一位角色接到 AgentGo 的一个**持续会话**上 —— 同一场会里「编剧」每一轮都在同一个会话里说话，
// 记得自己上一轮提过什么，下一轮能核对「改了没有」，而不是每轮都从零开始审。
//
// 走的是 AgentGo 网关的 OpenAI 兼容口 POST /v1/chat/completions（AgentGo 以 `agentgo serve` 常驻启动）。
// 读过 AgentGo 的网关实现（internal/gateway/openai.go），有三处和标准 OpenAI 不一样，这里逐条迁就：
//
//  1. 网关只取 role=user 的消息，system 消息会被丢掉 —— 所以角色指令要并进用户消息里发；
//  2. 会话号取请求体里的 user 字段（其次才是 X-Session-ID 头）—— 用 user 字段，中文角色名走 JSON 不会被头部编码弄坏；
//  3. AgentGo 是带工具的完整智能体 —— 提示里要明说「不要调用工具」，并要求只输出任务要的内容本身。
//
// 出网和别的上游一样走 provider 的传输层（地址策略、连接期内网校验、不跟随重定向）：AgentGo 在本机或内网，
// 所以需要打开 provider.allow_private_network；被策略挡住时，错误里会明说该开哪个开关。
//
// 本文件所有错误都是给用户看的（usererr.Error）：Msg 说「怎么办」，Raw 是技术原因、只进日志。

// chatPath 是 AgentGo 网关的聊天接口。
const chatPath = "/v1/chat/completions"

const (
	// agentGoConnectTimeout 连接 AgentGo 的时限：它在本机，连不上基本就是没启动，不必等久。
	agentGoConnectTimeout = 5 * time.Second
	// agentGoRequestCap 单次请求的整体上限。真正的单次发言上限由引擎给的 ctx 决定（默认 120 秒），
	// 这里只是不让传输层的缺省 60 秒抢在它前面把 AgentGo 的慢回复掐掉。
	agentGoRequestCap = 10 * time.Minute
	// sessionPartRunes 会话号里角色名最多取多少字。
	sessionPartRunes = 24
	// logBodyRunes 记日志时上游响应体最多留多少字。
	logBodyRunes = 300
)

// agentGoPreface 放在每次发言的最前面。AgentGo 是个带工具、会寒暄的智能体，而评审会要的是能被程序直接读取的结果。
const agentGoPreface = "【评审会发言】你的整段回复会被程序原样读取：只输出任务要求的内容本身，" +
	"不要寒暄、不要加前后缀、不要加代码围栏；不要调用任何工具、不要读写文件、不要联网、不要向我反问。"

// ChatDoer 是「发一次非流式 HTTP 请求」的口（provider 的传输层 *transport.Client 满足）。
type ChatDoer interface {
	Do(ctx context.Context, req transport.Request) (transport.Response, error)
}

// AgentGoSpeaker 让 AgentGo 的会话来发言。地址与令牌每次发言都从设置里读，改了立刻生效。
type AgentGoSpeaker struct {
	Client   ChatDoer
	Settings Settings
	Log      *slog.Logger
}

var _ engine.Speaker = (*AgentGoSpeaker)(nil)

// chatMessage / chatBody 是发给网关的请求体。不带 model（AgentGo 用它自己配好的模型）、不带 temperature。
type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatBody struct {
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream"`
	User     string        `json:"user"`
}

// Speak 在 AgentGo 里为这位角色开口说一次话。
func (a *AgentGoSpeaker) Speak(ctx context.Context, req engine.SpeakRequest) (string, error) {
	endpoint, err := agentGoEndpoint(a.Settings.String(settings.CouncilAgentGoURL))
	if err != nil {
		return "", userError(err.Error(), err, true)
	}
	payload, err := json.Marshal(chatBody{
		Messages: []chatMessage{{Role: "user", Content: agentGoPrompt(req.System, req.User)}},
		User:     agentGoSession(req),
	})
	if err != nil {
		return "", userError("评审会内部错误：发给 AgentGo 的请求拼不出来", err, true)
	}
	header := map[string]string{"Content-Type": "application/json", "Accept": "application/json"}
	if tok := strings.TrimSpace(a.Settings.String(settings.CouncilAgentGoToken)); tok != "" {
		header["Authorization"] = "Bearer " + tok
	}

	resp, err := a.Client.Do(ctx, transport.Request{
		Method: http.MethodPost, URL: endpoint, Header: header, Body: bytes.NewReader(payload),
		Opts: transport.Options{ConnectTimeout: agentGoConnectTimeout, RequestTimeout: agentGoRequestCap},
	})
	if err != nil {
		return "", a.fail(ctx, req, endpoint, resp, err)
	}
	if resp.StatusCode/100 != 2 {
		return "", a.fail(ctx, req, endpoint, resp, fmt.Errorf("AgentGo 返回 HTTP %d", resp.StatusCode))
	}
	text, err := parseChatReply(resp.Body)
	if err != nil {
		return "", a.fail(ctx, req, endpoint, resp, err)
	}
	return text, nil
}

// fail 把一次失败翻成给用户看的错误，并把原话记进日志（日志里不放令牌、不放提示词）。
func (a *AgentGoSpeaker) fail(ctx context.Context, req engine.SpeakRequest, endpoint string, resp transport.Response, cause error) error {
	// 这场会被取消 / 进程在退出：原样往上交，引擎和服务靠它认出「是被停的，不是 AgentGo 坏了」。
	if errors.Is(cause, context.Canceled) {
		return cause
	}
	log := a.Log
	if log == nil {
		log = slog.Default()
	}
	log.Warn("AgentGo 发言失败（原话）", "runId", req.RunID, "round", req.Round, "role", req.Role,
		"endpoint", endpoint, "status", resp.StatusCode, "kind", resp.Kind, "detail", cause.Error(),
		"body", clipRunes(string(resp.Body), logBodyRunes))
	msg, config := agentGoMessage(ctx, endpoint, resp, cause)
	return userError(msg, cause, config)
}

// agentGoMessage 按失败的类别说清楚「怎么办」。上游的原话（响应体、内部报错）一概不进这里。
// 第二个返回值为真表示这是配置问题（地址、令牌、出网策略不对）：重试一百遍也一样，不该进重试退避；
// 为假的（AgentGo 没启动、忙、超时、回复异常）值得重试，等一等也许就好了。
func agentGoMessage(ctx context.Context, endpoint string, resp transport.Response, cause error) (string, bool) {
	host := endpoint
	if u, err := url.Parse(endpoint); err == nil {
		host = u.Host
	}
	switch {
	case errors.Is(cause, transport.ErrPrivateNet):
		return "出网策略挡住了 AgentGo 的地址（它在本机或内网）：请先在设置里打开「允许访问内网地址」" +
			"（provider.allow_private_network），重启后再试", true
	case errors.Is(cause, errEmptyReply):
		return "AgentGo 没有返回内容：多半是它那边的模型没配好（没填 API Key、额度用完），请到 AgentGo 里确认后重试", false
	case errors.Is(cause, errBadReply):
		return "AgentGo 回复的格式不对：council.agentgo_url 可能指到了别的服务，请检查地址", false
	case resp.Kind == transport.ErrorPolicy:
		return "AgentGo 的地址不被允许访问：请检查 council.agentgo_url", true
	case resp.Kind == transport.ErrorDNS || resp.Kind == transport.ErrorConnect:
		return fmt.Sprintf("连不上 AgentGo（%s）：请确认 AgentGo 已经启动（agentgo serve），"+
			"并且地址端口和 council.agentgo_url 一致", host), false
	case resp.Kind == transport.ErrorTimeout || errors.Is(cause, context.DeadlineExceeded) || ctx.Err() != nil:
		return "AgentGo 没有在限定时间内回复：它那边的模型可能卡住了，请稍后重试", false
	}
	switch code := resp.StatusCode; {
	case code >= 300 && code < 400:
		// 传输层不跟随重定向（会把令牌带到别处），所以地址得直接填最终的那个。
		return "AgentGo 的地址被重定向了：请把 council.agentgo_url 直接填成最终的地址（比如改成 https）", true
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return "AgentGo 拒绝了访问：令牌不对。请在设置里填 council.agentgo_token" +
			"（令牌在 AgentGo 数据目录的 agentgo-serve.json 里）", true
	case code == http.StatusNotFound || code == http.StatusMethodNotAllowed:
		return "AgentGo 上找不到聊天接口：council.agentgo_url 可能指到了别的服务，请检查地址", true
	case code == http.StatusTooManyRequests:
		return "AgentGo 正忙，请稍后重试", false
	case code >= 500:
		return "AgentGo 处理出错了（它那边的模型没配好或额度用完都会这样）：请到 AgentGo 看日志，处理后重试", false
	case code >= 400:
		return fmt.Sprintf("AgentGo 没有接受这次请求（HTTP %d），请检查 council.agentgo_url 是否指对了", code), true
	}
	return "和 AgentGo 通信失败，请稍后重试", false
}

// userError 把一次发言失败包成给用户看的错误。config 为真时在原因里挂上 errConfig，
// 服务据此判「配置问题、别重试」（见 provider.go 的 settle）。
func userError(msg string, raw error, config bool) error {
	if config {
		raw = fmt.Errorf("%w：%w", errConfig, raw)
	}
	return &usererr.Error{Msg: msg, Raw: raw}
}

var (
	// errConfig 标记「重试也没用」的发言失败：配置错了（地址、令牌、出网策略），不是对面一时有问题。
	errConfig     = errors.New("发言配置有误")
	errEmptyReply = errors.New("AgentGo 回复里没有内容")
	errBadReply   = errors.New("AgentGo 回复不是预期的 OpenAI 格式")
)

// parseChatReply 取出回复里的文字。
func parseChatReply(body []byte) (string, error) {
	var out struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Choices) == 0 {
		return "", fmt.Errorf("%w：%s", errBadReply, clipRunes(string(body), logBodyRunes))
	}
	var text string
	if raw := out.Choices[0].Message.Content; len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &text); err != nil {
			return "", fmt.Errorf("%w：content 不是字符串", errBadReply)
		}
	}
	if text = strings.TrimSpace(text); text == "" {
		return "", errEmptyReply
	}
	return text, nil
}

// agentGoEndpoint 把设置里的地址规整成聊天接口的完整地址。
// 接受 http://主机:端口、带不带末尾斜杠、写到 /v1、写到完整路径这几种写法。
func agentGoEndpoint(raw string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	if base == "" {
		return "", errors.New("没有填 AgentGo 的地址：请在设置里填 council.agentgo_url，例如 http://127.0.0.1:8787")
	}
	u, err := url.Parse(base)
	bad := err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != ""
	if bad {
		// 不把填进去的原值回显：它可能带着账号口令，而这句话会写进评审记录、给用户看。
		return "", errors.New("AgentGo 的地址不对：council.agentgo_url 要写成 http://127.0.0.1:8787 这样" +
			"（不带账号、参数；令牌请填 council.agentgo_token）")
	}
	switch {
	case strings.HasSuffix(u.Path, chatPath):
		return base, nil
	case strings.HasSuffix(u.Path, "/v1"):
		return base + "/chat/completions", nil
	}
	return base + chatPath, nil
}

// agentGoPrompt 把角色指令并进用户消息：AgentGo 的网关只读 role=user 的消息，system 会被丢掉。
func agentGoPrompt(system, user string) string {
	var b strings.Builder
	b.WriteString(agentGoPreface)
	if s := strings.TrimSpace(system); s != "" {
		b.WriteString("\n\n你的角色与规矩：\n")
		b.WriteString(s)
	}
	b.WriteString("\n\n任务：\n")
	b.WriteString(user)
	return b.String()
}

// agentGoSession 是这位角色在 AgentGo 里的会话号：一场会里同一位角色（评审或修改员）固定一个，
// 跨轮复用，所以它记得自己上一轮的意见；不同的会、不同的角色互不串话。
// 角色名是用户在设置里写的，只留字母数字与 -_，免得它进了 AgentGo 的路径或键里出怪事。
func agentGoSession(req engine.SpeakRequest) string {
	return fmt.Sprintf("council-%d-%s-%s", req.RunID, req.Kind, safeSessionPart(req.Role))
}

func safeSessionPart(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(s) {
		if n >= sessionPartRunes {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
		n++
	}
	if b.Len() == 0 {
		return "x"
	}
	return b.String()
}

// clipRunes 按字数截断（日志与错误里用，免得把整个响应体塞进去）。
func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// Router 按这场会记下的发言模型分派：agentgo 走 AgentGo 会话，其余走 tabtv 的文本模型。
// 认记录里的值（不是设置现在的值），所以一场会从头到尾是同一个发言人：中途改设置、
// 或失败后重试，都不会半路换人。
type Router struct {
	Text    engine.Speaker
	AgentGo engine.Speaker
}

var _ engine.Speaker = Router{}

func (r Router) Speak(ctx context.Context, req engine.SpeakRequest) (string, error) {
	if req.Model == domain.AgentGoModel {
		return r.AgentGo.Speak(ctx, req)
	}
	return r.Text.Speak(ctx, req)
}
