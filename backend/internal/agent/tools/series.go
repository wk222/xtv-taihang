package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/li904338203/xtv/backend/internal/agent/app"
	"github.com/li904338203/xtv/backend/internal/agent/domain"
	collab "github.com/li904338203/xtv/backend/internal/collaboration/domain"
)

// series_update：改本项目所属系列（连续剧）的设定 —— 梗概、圣经、精简记忆、角色卡、本集集号。
//
// 系列 = 文件夹，一集 = 文件夹里的一个项目：设定放在系列上，每一集的智能体自动读到
// （系统提示词的「系列设定」一节），不再靠每个项目各抄一份 /.memory.md。
// 免费，只改文字设定，不碰画布与生成，所以规划态也能用（定全剧本来就在规划阶段）。

// SeriesUpdate 是 series_update 工具。
type SeriesUpdate struct{ Series app.Series }

func (SeriesUpdate) Name() domain.ToolName { return domain.ToolSeriesUpdate }
func (SeriesUpdate) Paid() bool            { return false }
func (SeriesUpdate) Action() collab.Action { return collab.ActionEdit }

func (SeriesUpdate) Description() string {
	return "改本项目所属系列（连续剧）的设定。系列设定对全系列每一集生效，下一轮起会出现在你的「系列设定」里。" +
		"只传要改的字段：logline 一句话梗概；bible 全剧圣经（集数表、场景表、画面与声音规则，整篇替换）；" +
		"memory 精简记忆（≤1500 字，每一轮都带，写画面规则与当前进度）；characters 角色卡（按名字合并：" +
		"同名只覆盖你给了值的字段，没提到的角色保持原样）；episodeNo 本项目是第几集。" +
		"appearance 是「固定外观描述」，每一集每一镜的提示词都要逐字复用，写：物种/品种、毛色或服装、体型、最显眼的 1~2 个特征。" +
		"项目还不属于任何系列时必须给 name（系列名），会建同名文件夹并把本项目放进去。"
}

func (SeriesUpdate) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"name":{"type":"string","description":"系列名；项目还不属于任何系列时必填"},` +
		`"logline":{"type":"string"},"bible":{"type":"string"},"memory":{"type":"string"},` +
		`"episodeNo":{"type":"integer","minimum":1},` +
		`"characters":{"type":"array","items":{"type":"object","required":["name"],"properties":{` +
		`"name":{"type":"string"},"appearance":{"type":"string"},"voice":{"type":"string"},"note":{"type":"string"}},` +
		`"additionalProperties":false}}},"additionalProperties":false}`)
}

type seriesUpdateArgs struct {
	Name       string  `json:"name"`
	Logline    *string `json:"logline"`
	Bible      *string `json:"bible"`
	Memory     *string `json:"memory"`
	EpisodeNo  *int    `json:"episodeNo"`
	Characters []struct {
		Name       string `json:"name"`
		Appearance string `json:"appearance"`
		Voice      string `json:"voice"`
		Note       string `json:"note"`
	} `json:"characters"`
}

func (t SeriesUpdate) Run(ctx context.Context, rc RunContext, args json.RawMessage) (ToolResult, error) {
	if t.Series == nil {
		return ToolResult{}, fmt.Errorf("系列功能未接入")
	}
	var a seriesUpdateArgs
	if err := ptDecode(args, &a, false); err != nil {
		return ToolResult{}, err
	}
	if a.Logline == nil && a.Bible == nil && a.Memory == nil && a.EpisodeNo == nil && len(a.Characters) == 0 {
		return ToolResult{}, fmt.Errorf("没有要改的内容：至少给 logline / bible / memory / characters / episodeNo 之一")
	}
	in := app.SeriesUpdate{Name: strings.TrimSpace(a.Name), Logline: a.Logline, Bible: a.Bible,
		Memory: a.Memory, EpisodeNo: a.EpisodeNo}
	for _, c := range a.Characters {
		in.Characters = append(in.Characters, app.SeriesCharacterInput{
			Name: c.Name, Appearance: c.Appearance, Voice: c.Voice, Note: c.Note})
	}
	res, err := t.Series.UpdateSeries(ctx, rc.WorkspaceID, rc.ProjectID, rc.Role, in)
	if err != nil {
		return ToolResult{}, fmt.Errorf("改系列设定失败：%w", err)
	}
	changed := []string{}
	for _, f := range []struct {
		on   bool
		name string
	}{
		{a.Logline != nil, "梗概"}, {a.Bible != nil, "圣经"}, {a.Memory != nil, "记忆"},
		{len(a.Characters) > 0, "角色卡"}, {a.EpisodeNo != nil, "集号"},
	} {
		if f.on {
			changed = append(changed, f.name)
		}
	}
	out := map[string]any{"ok": true, "seriesName": res.SeriesName, "created": res.Created,
		"characters": res.Characters, "changed": changed}
	return ToolResult{
		Content: ptJSON(out),
		Display: ptJSON(map[string]any{"seriesName": res.SeriesName, "created": res.Created, "changed": changed}),
	}, nil
}

var _ app.Tool = SeriesUpdate{}
