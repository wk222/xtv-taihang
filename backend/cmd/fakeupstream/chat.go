package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// 评审会（M3/M4）用的 OpenAI Chat 兼容假上游：按系统指令认出是评审还是修改员，按方案内容出剧本。
//
//	POST /v1/chat/completions
//	  - 系统指令以「你是视频提示词设计师」开头 → 修改员：回一份带「【修改稿】」记号的新方案
//	    （稿里带「另一稿」的，回另一份新方案：同一个提示词两场会改出不同的定稿，验收时才分得清是哪一场）；
//	  - 待评方案里没有「【修改稿】」 → 评审：不通过，给一条必改项；
//	  - 待评方案里有「【修改稿】」   → 评审：通过。
//
// 所以一场会固定是：第 1 轮两位评审都不通过 → 修改员改稿 → 第 2 轮两位评审都通过（共 4 次评审 + 1 次修改员发言）。
// 与 backend/desktop/council_e2e_test.go 里的假上游同一套剧本；浏览器端到端靠它走完整个界面流程。
//
// -chat-delay 让每次发言都等一会儿：评审会很快就开完，不放慢的话浏览器看不到「评审中」。

const (
	// 修改员（假上游）给出的新稿：过机检（带无字幕声明），且带着「【修改稿】」的记号，假评审凭它在第二轮放行。
	chatRevisedPlan = "【修改稿】无字幕。黑狗四脚着地站在地面，镜头缓慢推近。再次声明：无字幕。"
	// 草稿里带「另一稿」时改出的新稿（同样过机检）
	chatRevisedPlanB = "【修改稿】无字幕。白狗四脚着地站在地面，镜头缓慢拉远。再次声明：无字幕。"
	chatAnotherDraft = "另一稿"
	chatReviserHead  = "你是视频提示词设计师"
	chatPlanMarker   = "待评审提示词：\n"
	chatPlanTail     = "\n\n只输出一个 JSON"
)

// chat 处理一次发言。
func (s *server) chat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var system, user string
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			system = m.Content
		case "user":
			user = m.Content
		}
	}
	// 评审的用户消息里「待评审提示词：」后面是这一轮评的方案。
	_, plan, _ := strings.Cut(user, chatPlanMarker)
	plan, _, _ = strings.Cut(plan, chatPlanTail)

	var reply string
	switch {
	case strings.HasPrefix(system, chatReviserHead):
		s.revisers.Add(1)
		reply = chatRevisedPlan
		if strings.Contains(user, chatAnotherDraft) {
			reply = chatRevisedPlanB
		}
	case strings.Contains(plan, "【修改稿】"):
		s.critics.Add(1)
		reply = `{"pass": true, "issues": [], "suggestions": []}`
	default:
		s.critics.Add(1)
		reply = `{"pass": false, "issues": ["镜头一 - 画面太平 - 补一个明确的镜头运动"], "suggestions": []}`
	}
	if s.chatDelay > 0 {
		select {
		case <-time.After(s.chatDelay):
		case <-r.Context().Done():
			return
		}
	}
	writeJSON(w, map[string]any{
		"id": "chatcmpl-fake", "object": "chat.completion", "model": "fake-chat",
		"choices": []any{map[string]any{
			"index": 0, "finish_reason": "stop",
			"message": map[string]any{"role": "assistant", "content": reply},
		}},
	})
}
