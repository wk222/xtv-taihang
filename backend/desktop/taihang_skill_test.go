package desktop

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestWithDefaultSkill(t *testing.T) {
	cases := []struct {
		name, in string
		want     string // 期望的 skillCode；"-" 表示原样不动
	}{
		{"没带技能", `{"message":{"text":"hi"}}`, baseSkillCode},
		{"技能是空串", `{"skillCode":"","message":{"text":"hi"}}`, baseSkillCode},
		{"通用场景", `{"scene":"general","message":{"text":"hi"}}`, baseSkillCode},
		{"用户选了技能", `{"skillCode":"film_multishot","message":{"text":"hi"}}`, "film_multishot"},
		{"营销场景不动", `{"scene":"marketing","message":{"text":"hi"}}`, "-"},
		{"不是对象", `[1,2]`, "-"},
		{"不是 JSON", `oops`, "-"},
	}
	for _, c := range cases {
		out := withDefaultSkill([]byte(c.in))
		if c.want == "-" {
			if string(out) != c.in {
				t.Errorf("%s：应原样返回，得到 %s", c.name, out)
			}
			continue
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(out, &m); err != nil {
			t.Fatalf("%s：输出不是 JSON：%v", c.name, err)
		}
		if got := jsonString(m["skillCode"]); got != c.want {
			t.Errorf("%s：skillCode=%q，想要 %q", c.name, got, c.want)
		}
		if _, ok := m["message"]; !ok {
			t.Errorf("%s：message 丢了", c.name)
		}
	}
}

func TestDefaultSkillMiddleware_只改建会话(t *testing.T) {
	var gotBody string
	var gotLen int64
	h := defaultSkillMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody, gotLen = string(b), r.ContentLength
	}))
	call := func(method, path, body string) {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, path, strings.NewReader(body)))
	}
	call(http.MethodPost, "/api/v1/agent/sessions", `{"message":{"text":"hi"}}`)
	if !strings.Contains(gotBody, baseSkillCode) || gotLen != int64(len(gotBody)) {
		t.Fatalf("建会话没补默认技能或长度不对：%s（%d）", gotBody, gotLen)
	}
	call(http.MethodPost, "/api/v1/agent/sessions/1/messages", `{"text":"hi"}`)
	if strings.Contains(gotBody, baseSkillCode) {
		t.Fatalf("发消息不该被改：%s", gotBody)
	}
	call(http.MethodGet, "/api/v1/agent/sessions", ``)
	if gotBody != "" {
		t.Fatalf("GET 不该有体：%s", gotBody)
	}
}

func TestMarkerVersion(t *testing.T) {
	if got := markerVersion("正文\n\n" + skillMarker(7)); got != 7 {
		t.Fatalf("版本=%d", got)
	}
	if markerVersion("没有标记") != 0 || markerVersion(skillMarkerPrefix+"x -->") != 0 {
		t.Fatal("没有或写坏的标记应读成 0")
	}
}

// 技能清单里的 code 与这里的已知表一致（防手误）。⚠️ 它不会在上游改名时变红：合并上游后要对照
// 种子（internal/platform/seed/agent_skill*.go）人工核对 code 与附属文档名。
func TestTaihangSkills_引用的技能都存在(t *testing.T) {
	known := map[string]bool{
		"taihang_video_gate": true, "video_single": true, "film_multishot": true, "story_topic": true,
		"character_refs": true, "video_extend": true, "storyboard_grid_video": true, "video_fix": true,
		"sound_design": true, "image_craft": true, "canvas_basics": true, "taihang_series": true,
	}
	rows := regexp.MustCompile(`(?m)^\| ([a-z_]+) \|`).FindAllStringSubmatch(strings.Replace(baseSkillBody, "| code |", "|", 1), -1)
	if len(rows) != len(known) {
		t.Fatalf("清单 %d 行，已知 %d 个", len(rows), len(known))
	}
	for _, r := range rows {
		if !known[r[1]] {
			t.Errorf("清单里的 %s 不在已知技能里", r[1])
		}
	}
	for _, s := range taihangSkills() {
		if markerVersion(s.in.Body) != s.version {
			t.Errorf("%s：正文末尾的版本标记与 version 不一致", s.in.Code)
		}
	}
}
