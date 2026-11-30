package desktop

import (
	"encoding/json"
	"os"
	"testing"
)

// 设了 TABTV_DUMP_EXT_TOOLS=<文件> 就把清单写出去：给 AgentGo 那边的校验、或手工放进它的数据目录用。
// 没设时只检查清单能序列化、工具名唯一。
func TestExtManifest_可序列化且名字唯一(t *testing.T) {
	g := newExtGateway(nil, 1, 1)
	m := g.manifestFor("http://127.0.0.1:8180")
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range g.tools {
		if names[tool.Name] {
			t.Errorf("工具名重复：%s", tool.Name)
		}
		names[tool.Name] = true
	}
	if out := os.Getenv("TABTV_DUMP_EXT_TOOLS"); out != "" {
		if err := os.WriteFile(out, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
