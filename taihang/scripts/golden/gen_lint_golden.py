r"""用 kennel-studio 里**原版** prompt_lint.lint_prompt 给机检黄金样本出标准答案。

仅开发期用（改规则 / 改样本时跑一次）：Go 测试与部署都不依赖 Python，只读产物 lint_golden.json。
用法：先运行 gen_lint_cases.ps1 生成输入，再
    python taihang/scripts/golden/gen_lint_golden.py
原版实现的位置可用环境变量 KENNEL_LIB 覆盖（默认 D:\AI短剧\kennel-studio\lib）。
"""
import json
import os
import sys
from pathlib import Path

sys.path.insert(0, os.environ.get("KENNEL_LIB", r"D:\AI短剧\kennel-studio\lib"))
from kennel.prompt_lint import lint_prompt  # noqa: E402

base = Path(__file__).resolve().parents[3] / "backend" / "internal" / "council" / "domain" / "testdata"
cases = json.loads((base / "lint_cases.json").read_text(encoding="utf-8"))
golden = [{"name": c["name"], "hits": [list(h) for h in lint_prompt(c["text"])]} for c in cases]
(base / "lint_golden.json").write_text(
    json.dumps(golden, ensure_ascii=False, separators=(",", ":")), encoding="utf-8", newline="\n")
codes: dict[str, int] = {}
for g in golden:
    for code, _ in g["hits"]:
        codes[code] = codes.get(code, 0) + 1
print(f"cases={len(golden)} with_hits={sum(1 for g in golden if g['hits'])} codes={codes}")