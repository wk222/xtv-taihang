// Package domain 是评审会（太行二开 M3）的纯逻辑层：机检规则、评审裁决的解析、提示词与清单、
// 评审记录的数据形状。不碰数据库、不调模型、不读配置 —— 引擎与服务在上面一层组装。
//
// 设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §6、§15。
package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

// 内置厂商与模型：评审会在画布上就是一个普通的文本模型，选它就开会。
const (
	ProviderCode = "taihang"
	ModelCode    = "taihang_council"
	// Operation 评审会只绑这一个操作：文本进、文本出。
	Operation = "text2text"
)

// AgentGoModel 是「发言模型」里留给 AgentGo 的保留名：Config.Model 取这个值，这场会就由 AgentGo 的会话发言，
// 不再从 tabtv 的文本模型目录里挑（AgentGo 用它自己配好的模型）。设置 council.model 或会商指令
// 「@会商 模型=agentgo」都能选它。发言人认的是记录里这个值，所以一场会从头到尾是同一个发言人，
// 中途改设置不会换人。
const AgentGoModel = "agentgo"

// Version 是评审规则的版本：角色指令、清单、机检规则任何一处改了就加一，
// 记录里带着它，事后能说清「这份结论是按哪一版规矩评的」。
//
// 版本史：1 = 初版（移植自原型）；2 = 评审指令写明「台词原文只在需求单里，提示词没有台词是对的」
// （真跑里编剧与机检、修改员来回翻：编剧要台词、机检不许有，三轮都过不了）。
const Version = 2

// Status 是一次评审会的进度。
type Status string

const (
	StatusRunning   Status = "running"
	StatusDone      Status = "done"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
)

// 评审结论。只有 READY 才算「评过了」；BLOCKED 仍然会返回最后一版方案与未解决的原因。
const (
	VerdictReady   = "READY"
	VerdictBlocked = "BLOCKED"
)

// 结束原因（Run.Note）。
const (
	NoteRoundsExhausted = "rounds_exhausted" // 到轮数上限仍有必改项
	NoteNoChange        = "no_change"        // 修改员没有改动方案，再评也是同样的结论，提前结束
	// NoteNotStarted：准备阶段就被拒了（没有输入、输入太长、没有可用的发言模型），一轮都没开过。
	// 这条记录只为让用户看到原因；它不是「开到一半失败」，所以不能被续开。
	NoteNotStarted = "not_started"
)

// 输入长度上限（字符）：评审会每轮要把全文发给每位评审与修改员，太长的输入成本和失败率都会放大。
const MaxInputRunes = 20000

// 配置边界。
const (
	DefaultRounds      = 3
	MaxRounds          = 5
	DefaultMaxParallel = 2
	MaxMaxParallel     = 4
)

// 机检严重度（对应原型 Budget.prompt_lint）：
//
//	enforce：命中都算错误，批准时必须明确放行；warn：只给警告；off：不查。
const (
	LintEnforce = "enforce"
	LintWarn    = "warn"
	LintOff     = "off"
)

// Config 是一次评审会的配置，受理那一刻定下来并写进记录：之后改设置不影响已经开始的会。
type Config struct {
	Model       string   `json:"model"`
	Rounds      int      `json:"rounds"`
	Critics     []string `json:"critics"`
	MaxParallel int      `json:"maxParallel"`
	LintMode    string   `json:"lintMode"`
}

// LintIssue 是一条机检命中。
type LintIssue struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// LintReport 是机检结果：Errors 非空表示有必须处理的问题。
type LintReport struct {
	Errors   []LintIssue `json:"errors"`
	Warnings []LintIssue `json:"warnings"`
}

// OK 没有错误（警告不拦）。
func (r LintReport) OK() bool { return len(r.Errors) == 0 }

// Opinion 是一位评审对某一版方案的裁决。
type Opinion struct {
	Role        string   `json:"role"`
	Passed      bool     `json:"passed"`
	Issues      []string `json:"issues"`
	Suggestions []string `json:"suggestions"`
	// Note 解析失败、自相矛盾等说明，不参与判定。
	Note string `json:"note,omitempty"`
	// PlanHash 这份裁决评的是哪一版方案。
	PlanHash string `json:"planHash"`
	// Raw 模型原话（截断），给人复盘评审为什么这么说。
	Raw string `json:"raw,omitempty"`
}

// Revision 是修改员按必改项改出来的新方案。
type Revision struct {
	Text string `json:"text"`
	// Unreviewed 为真表示这是最后一轮之后的修改稿：没有再经过评审。
	Unreviewed bool `json:"unreviewed,omitempty"`
}

// Round 是一轮：机检 → 评审（并行）→ 有意见则修改。
type Round struct {
	Index    int        `json:"index"`
	PlanIn   string     `json:"planIn"`
	PlanHash string     `json:"planHash"`
	Lint     LintReport `json:"lint"`
	Opinions []Opinion  `json:"opinions"`
	// Passed 本轮机检无错误、且全部评审通过。
	Passed     bool       `json:"passed"`
	Revision   *Revision  `json:"revision,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// Done 这一轮是否已经完整结束（续跑时只认完整结束的轮次）。
func (r Round) Done() bool { return r.FinishedAt != nil }

// Out 这一轮结束时的方案：改过取改后的，没改取原样。
func (r Round) Out() string {
	if r.Revision != nil {
		return r.Revision.Text
	}
	return r.PlanIn
}

// Run 是一次评审会的完整记录（表 council_run 一行）。
type Run struct {
	ID           int64  `json:"id,string"`
	WorkspaceID  int64  `json:"-"`
	GenerationID int64  `json:"generationId,string"`
	Status       Status `json:"status"`
	// Verdict 只有 Status=done 才有：READY / BLOCKED。
	Verdict string `json:"verdict,omitempty"`
	Version int    `json:"version"`
	Config  Config `json:"config"`
	// Input 受理时拼好的输入（上游文本 + 自身提示词，去掉指令行）：既是第 1 轮的待评方案，也是所有评审的「需求单」。
	Input  string  `json:"input"`
	Rounds []Round `json:"rounds"`
	// FinalText 到目前为止最好的方案：READY 时是通过评审的那一版；BLOCKED 时是最后一版修改稿。
	FinalText string     `json:"finalText"`
	FinalHash string     `json:"finalHash,omitempty"`
	Lint      LintReport `json:"lint"`
	Note      string     `json:"note,omitempty"`
	Error     string     `json:"error,omitempty"`
	StartedAt time.Time  `json:"startedAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	// FinishedAt 终态时间。
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// Plan 当前的方案：最后一个完整结束的轮次的产出，没有则是输入。
func (r Run) Plan() string {
	for i := len(r.Rounds) - 1; i >= 0; i-- {
		if r.Rounds[i].Done() {
			return r.Rounds[i].Out()
		}
	}
	return r.Input
}

// PlanHash 方案的身份：去首尾空白后哈希。裁决带上它，闸门据此确认「评审的就是这一份」。
func PlanHash(plan string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(plan)))
	return hex.EncodeToString(sum[:])[:12]
}

// NormalizeLintMode 把设置值收成三种之一；不认识的一律按最严的 enforce（宁可拦、不可漏）。
func NormalizeLintMode(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case LintWarn:
		return LintWarn
	case LintOff:
		return LintOff
	}
	return LintEnforce
}

// NewConfig 把设置里读到的原始值收成合法配置（越界取边界、角色去重并过滤掉没有清单的）。
func NewConfig(model string, rounds int, critics string, maxParallel int, lintMode string) Config {
	if rounds <= 0 {
		rounds = DefaultRounds
	}
	rounds = min(rounds, MaxRounds)
	if maxParallel <= 0 {
		maxParallel = DefaultMaxParallel
	}
	maxParallel = min(maxParallel, MaxMaxParallel)
	return Config{
		Model: strings.TrimSpace(model), Rounds: rounds, Critics: ParseCritics(critics),
		MaxParallel: maxParallel, LintMode: NormalizeLintMode(lintMode),
	}
}
