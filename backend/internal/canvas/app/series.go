package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/li904338203/xtv/backend/internal/canvas/domain"
	"github.com/li904338203/xtv/backend/internal/canvas/repo"
	collab "github.com/li904338203/xtv/backend/internal/collaboration/domain"
	"github.com/li904338203/xtv/backend/internal/transport/errcode"
	"github.com/li904338203/xtv/backend/internal/transport/httpx"
)

// 系列（连续剧，迁移 09005）的应用服务：系列 = 文件夹，一集 = 文件夹里的一个项目。
// HTTP（系列页）与智能体（series_update 工具、系统提示词里的「系列设定」）共用这里的校验与读写。

const (
	// 篇幅上限（按字符，不是字节）。memory 每一轮都会进智能体系统提示词，所以卡得最死。
	SeriesLoglineMax    = 500
	SeriesBibleMax      = 20000
	SeriesMemoryMax     = 1500
	SeriesCharactersMax = 40
	seriesNameMax       = 64
	seriesAppearanceMax = 500
	seriesVoiceMax      = 200
	seriesNoteMax       = 500
	seriesRefsMax       = 8
	seriesEpisodeMax    = 9999
	// 圣经放进系统提示词的字数上限：它每一轮都带着，太长会挤掉会话预算。
	seriesBibleInContext = 3000
)

func runeLimit(label, s string, max int) error {
	if n := utf8.RuneCountInString(s); n > max {
		return httpx.Errf(errcode.InvalidArgument, fmt.Sprintf("%s不能超过 %d 个字（现在 %d）", label, max, n))
	}
	return nil
}

// GetSeries 取系列页的完整视图。文件夹不是系列时也返回（IsSeries=false）。
func (s *Service) GetSeries(ctx context.Context, ws, folderID int64, role collab.Role) (repo.Series, error) {
	if err := requireRole(role, collab.ActionView); err != nil {
		return repo.Series{}, err
	}
	v, err := s.repo.GetSeries(ctx, ws, folderID)
	return v, wrapRepo(err)
}

// UpdateSeries 局部更新系列设定（设为系列 / 梗概 / 圣经 / 记忆）。
func (s *Service) UpdateSeries(ctx context.Context, ws, folderID int64, role collab.Role,
	p repo.SeriesPatch) error {
	if err := requireRole(role, collab.ActionEdit); err != nil {
		return err
	}
	if p.Logline != nil {
		if err := runeLimit("一句话梗概", *p.Logline, SeriesLoglineMax); err != nil {
			return err
		}
	}
	if p.Bible != nil {
		if err := runeLimit("全剧圣经", *p.Bible, SeriesBibleMax); err != nil {
			return err
		}
	}
	if p.Memory != nil {
		if err := runeLimit("系列记忆", *p.Memory, SeriesMemoryMax); err != nil {
			return err
		}
	}
	// 写了设定就等于想把它当系列用：不要求用户再额外点一次「设为系列」。
	if p.IsSeries == nil && (p.Logline != nil || p.Bible != nil || p.Memory != nil) {
		t := true
		p.IsSeries = &t
	}
	return wrapRepo(s.repo.UpdateSeries(ctx, ws, folderID, p))
}

// ReplaceSeriesCharacters 整体替换角色卡。
func (s *Service) ReplaceSeriesCharacters(ctx context.Context, ws, folderID int64, role collab.Role,
	chars []repo.SeriesCharacter) error {
	if err := requireRole(role, collab.ActionEdit); err != nil {
		return err
	}
	if len(chars) > SeriesCharactersMax {
		return httpx.Errf(errcode.InvalidArgument, fmt.Sprintf("角色最多 %d 个", SeriesCharactersMax))
	}
	seen := map[string]bool{}
	out := make([]repo.SeriesCharacter, 0, len(chars))
	for i, c := range chars {
		c.Name = strings.TrimSpace(c.Name)
		c.Appearance = strings.TrimSpace(c.Appearance)
		c.Voice = strings.TrimSpace(c.Voice)
		c.Note = strings.TrimSpace(c.Note)
		at := fmt.Sprintf("第 %d 个角色", i+1)
		if c.Name == "" {
			return httpx.Errf(errcode.InvalidArgument, at+"没有名字")
		}
		if seen[c.Name] {
			return httpx.Errf(errcode.DuplicateName, "角色重名："+c.Name)
		}
		seen[c.Name] = true
		for _, chk := range []struct {
			label, val string
			max        int
		}{
			{"角色名", c.Name, seriesNameMax}, {"固定外观描述", c.Appearance, seriesAppearanceMax},
			{"音色", c.Voice, seriesVoiceMax}, {"备注", c.Note, seriesNoteMax},
		} {
			if err := runeLimit(c.Name+"的"+chk.label, chk.val, chk.max); err != nil {
				return err
			}
		}
		if len(c.RefMediaIDs) > seriesRefsMax {
			return httpx.Errf(errcode.InvalidArgument, fmt.Sprintf("%s的参考图最多 %d 张", c.Name, seriesRefsMax))
		}
		for _, id := range c.RefMediaIDs {
			if !isDecimalID(id) {
				return httpx.Errf(errcode.InvalidArgument, c.Name+"的参考图 ID 非法")
			}
			if err := s.checkSeriesImage(ctx, ws, c.Name, id); err != nil {
				return err
			}
		}
		out = append(out, c)
	}
	err := s.repo.ReplaceCharacters(ctx, ws, folderID, s.nextID, out)
	return wrapRepo(err)
}

// checkSeriesImage 校验角色参考图：必须是本工作区的图片。
// ⚠️ 不区分「不存在」与「不是你的」（同输入解析，CD-23）；查询端口没接时拒绝而不是放行 ——
// 放行等于把别人的文件当成已授权资产写进提示词。
func (s *Service) checkSeriesImage(ctx context.Context, ws int64, who, id string) error {
	if s.mediaLookup == nil {
		return httpx.Errf(errcode.Internal, "媒体查询未接入，无法校验角色参考图")
	}
	mid, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return httpx.Errf(errcode.InvalidArgument, who+"的参考图 ID 非法")
	}
	info, err := s.mediaLookup.LookupInWorkspace(ctx, ws, mid)
	if err != nil || info.WorkspaceID != ws {
		return httpx.Errf(errcode.InvalidArgument, who+"的参考图不存在")
	}
	if info.Kind != "image" {
		return httpx.Errf(errcode.InvalidArgument, who+"的参考图必须是图片")
	}
	return nil
}

// SetEpisodeNo 设置 / 清除一个项目的集号。
func (s *Service) SetEpisodeNo(ctx context.Context, ws, projectID int64, role collab.Role, no *int) error {
	if err := requireRole(role, collab.ActionEdit); err != nil {
		return err
	}
	if no != nil && (*no < 1 || *no > seriesEpisodeMax) {
		return httpx.Errf(errcode.InvalidArgument, fmt.Sprintf("集号必须在 1~%d 之间", seriesEpisodeMax))
	}
	return wrapRepo(s.repo.SetEpisodeNo(ctx, ws, projectID, no))
}

// JoinSeries 把项目放进系列（文件夹），并给它下一个集号（现有最大集号 + 1）。
// 创造页「在系列里创作」用：项目与会话一起建，智能体第一轮就要读得到系列设定，所以在建会话之前完成。
// 项目已经有集号时保留不动（幂等重放不会让集号跳号）。
func (s *Service) JoinSeries(ctx context.Context, ws, projectID, folderID int64, role collab.Role) error {
	if err := requireRole(role, collab.ActionEdit); err != nil {
		return err
	}
	view, err := s.repo.GetSeries(ctx, ws, folderID)
	if err != nil {
		return wrapRepo(err)
	}
	if err := s.repo.MoveProjectToFolder(ctx, ws, projectID, folderID); err != nil {
		return wrapRepo(err)
	}
	next := 1
	for _, e := range view.Episodes {
		if e.ID == projectID {
			if e.EpisodeNo != nil {
				return nil
			}
			continue
		}
		if e.EpisodeNo != nil && *e.EpisodeNo >= next {
			next = *e.EpisodeNo + 1
		}
	}
	if next > seriesEpisodeMax {
		return nil
	}
	return wrapRepo(s.repo.SetEpisodeNo(ctx, ws, projectID, &next))
}

// SeriesProjectUpdate 是智能体（series_update 工具）对「本项目所属系列」的一次修改。
// 字符串指针与 EpisodeNo：nil = 不改；Characters 按名字合并（见 UpdateSeriesForProject）。
type SeriesProjectUpdate struct {
	// Name 项目还不在任何文件夹里时必填：用它建（或复用同名）文件夹作为系列，并把本项目放进去。
	Name       string
	Logline    *string
	Bible      *string
	Memory     *string
	Characters []repo.SeriesCharacter
	EpisodeNo  *int
}

// SeriesProjectUpdateResult 是修改结果（回给模型与会话卡片）。
type SeriesProjectUpdateResult struct {
	FolderID   int64
	SeriesName string
	// Created 这次新建了系列（文件夹）。
	Created bool
	// Characters 修改后系列里的角色数。
	Characters int
}

// UpdateSeriesForProject 改项目所属系列的设定。项目不在文件夹里时，要求给出系列名并建文件夹。
//
// 角色按名字合并：同名的角色只覆盖给了值（非空）的字段，没提到的角色保持原样 ——
// 模型一次只会说它这一轮动过的角色，整表替换会把其余角色悄悄删掉。
func (s *Service) UpdateSeriesForProject(ctx context.Context, ws, projectID int64, role collab.Role,
	in SeriesProjectUpdate) (SeriesProjectUpdateResult, error) {
	if err := requireRole(role, collab.ActionEdit); err != nil {
		return SeriesProjectUpdateResult{}, err
	}
	folderID, err := s.repo.ProjectFolderID(ctx, ws, projectID)
	if err != nil {
		return SeriesProjectUpdateResult{}, wrapRepo(err)
	}
	res := SeriesProjectUpdateResult{}
	if folderID == 0 {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return res, httpx.Errf(errcode.InvalidArgument,
				"这个项目还不属于任何系列：请在 name 里给出系列名（会建一个同名文件夹并把本项目放进去）")
		}
		clean, err := domain.ValidateFolderName(name)
		if err != nil {
			return res, httpx.Errf(errcode.InvalidArgument, err.Error())
		}
		if folderID, err = s.repo.FolderIDByName(ctx, ws, clean); err != nil {
			return res, wrapRepo(err)
		}
		if folderID == 0 {
			f, err := s.CreateFolder(ctx, ws, role, clean)
			if err != nil {
				return res, err
			}
			folderID, res.Created = f.ID, true
		}
		if err := s.repo.MoveProjectToFolder(ctx, ws, projectID, folderID); err != nil {
			return res, wrapRepo(err)
		}
	}
	patch := repo.SeriesPatch{Logline: in.Logline, Bible: in.Bible, Memory: in.Memory}
	t := true
	patch.IsSeries = &t
	if err := s.UpdateSeries(ctx, ws, folderID, role, patch); err != nil {
		return res, err
	}
	cur, err := s.repo.ListSeriesCharacters(ctx, ws, folderID)
	if err != nil {
		return res, wrapRepo(err)
	}
	if len(in.Characters) > 0 {
		cur = mergeCharacters(cur, in.Characters)
		if err := s.ReplaceSeriesCharacters(ctx, ws, folderID, role, cur); err != nil {
			return res, err
		}
	}
	if in.EpisodeNo != nil {
		if err := s.SetEpisodeNo(ctx, ws, projectID, role, in.EpisodeNo); err != nil {
			return res, err
		}
	}
	view, err := s.repo.GetSeries(ctx, ws, folderID)
	if err != nil {
		return res, wrapRepo(err)
	}
	res.FolderID, res.SeriesName, res.Characters = folderID, view.Name, len(view.Characters)
	return res, nil
}

// mergeCharacters 按名字把 add 合进 cur：同名只覆盖非空字段（参考图给了才换），新名字追加。
func mergeCharacters(cur, add []repo.SeriesCharacter) []repo.SeriesCharacter {
	idx := map[string]int{}
	for i, c := range cur {
		idx[strings.TrimSpace(c.Name)] = i
	}
	for _, a := range add {
		name := strings.TrimSpace(a.Name)
		i, ok := idx[name]
		if !ok {
			idx[name] = len(cur)
			cur = append(cur, a)
			continue
		}
		c := cur[i]
		if strings.TrimSpace(a.Appearance) != "" {
			c.Appearance = a.Appearance
		}
		if strings.TrimSpace(a.Voice) != "" {
			c.Voice = a.Voice
		}
		if strings.TrimSpace(a.Note) != "" {
			c.Note = a.Note
		}
		if len(a.RefMediaIDs) > 0 {
			c.RefMediaIDs = a.RefMediaIDs
		}
		cur[i] = c
	}
	return cur
}

// SeriesContext 返回项目所属系列放进智能体系统提示词的文本；项目不属于任何系列时返回空串。
// 取不到不报错（返回空串）：智能体没有系列设定照样能工作，不该因此整轮失败。
func (s *Service) SeriesContext(ctx context.Context, ws, projectID int64) string {
	ps, ok, err := s.repo.SeriesOfProject(ctx, ws, projectID)
	if err != nil || !ok {
		return ""
	}
	return SeriesContextText(ps)
}

// SeriesContextText 把系列设定写成给模型看的文本。
//
// 角色的「固定外观」逐字列出，并明说「逐字复用」：跨集长相一致全靠每一集的提示词里写的是同一句话。
// 圣经（可能很长）不放进来，只给梗概与精简记忆；模型要看全文时读系列页上的圣经由用户粘贴，
// 或让它在 series_update 里改记忆。
func SeriesContextText(ps repo.ProjectSeries) string {
	var b strings.Builder
	fmt.Fprintf(&b, "本项目属于系列《%s》", ps.Name)
	if ps.EpisodeNo != nil {
		fmt.Fprintf(&b, "的第 %d 集", *ps.EpisodeNo)
	}
	b.WriteString("。以下设定对全系列生效，每一集的提示词必须遵守：")
	if t := strings.TrimSpace(ps.Logline); t != "" {
		b.WriteString("\n- 一句话梗概：" + t)
	}
	if len(ps.Characters) > 0 {
		b.WriteString("\n- 角色卡（「固定外观」要逐字写进每一镜的提示词，不得改写、不得缩写）：")
		for _, c := range ps.Characters {
			fmt.Fprintf(&b, "\n  · %s：%s", c.Name, firstNonEmptyStr(c.Appearance, "（还没有写固定外观）"))
			if c.Voice != "" {
				b.WriteString("；音色：" + c.Voice)
			}
			if c.Note != "" {
				b.WriteString("；备注：" + c.Note)
			}
			if n := len(c.RefMediaIDs); n > 0 {
				// 参考图 mediaId 直接给模型：generate 的 inputs 里写 {kind:"reference",referenceId} 就能用，
				// 不用也不该让用户再去上传一遍。
				fmt.Fprintf(&b, "；参考图 %d 张，mediaId：%s", n, strings.Join(c.RefMediaIDs, "、"))
			}
		}
	}
	if t := strings.TrimSpace(ps.Memory); t != "" {
		b.WriteString("\n- 系列记忆（画面规则与进度）：\n" + t)
	}
	if t := strings.TrimSpace(ps.Bible); t != "" {
		b.WriteString("\n- 全剧圣经（集数表、场景表、画面与声音规则）：\n")
		if r := []rune(t); len(r) > seriesBibleInContext {
			b.WriteString(string(r[:seriesBibleInContext]) + "\n……（圣经过长，后面省略）")
		} else {
			b.WriteString(t)
		}
	}
	for _, c := range ps.Characters {
		if len(c.RefMediaIDs) > 0 {
			b.WriteString("\n- 角色参考图规则：某一镜里出现了有参考图的角色，这一镜的 generate 就要把该角色的参考图作为输入" +
				"（inputs 里 {kind:\"reference\", referenceId:\"<mediaId>\", order:N}，mediaId 见上面角色卡），" +
				"生成方式用带参考图的（图生视频 / 参考生视频），不要退回纯文字；同一镜里多个角色就放多张。参考图是用户已经上传好的，不要让用户再传。")
			break
		}
	}
	b.WriteString("\n要改系列设定（记忆、圣经、梗概、角色卡）用 series_update；它改的是整个系列，不只是这一集。")
	return b.String()
}

func firstNonEmptyStr(ss ...string) string {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func isDecimalID(s string) bool {
	if s == "" || len(s) > 19 || s[0] == '0' {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
