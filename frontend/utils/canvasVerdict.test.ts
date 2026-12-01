import { describe, expect, it } from "vitest";
import { connectionVerdict } from "~/utils/canvas";

const rules = [
  { sourceType: "image", targetType: "video", isAllowed: true },
  { sourceType: "text", targetType: "video", isAllowed: true },
  { sourceType: "video", targetType: "smartcut", isAllowed: true },
  { sourceType: "text", targetType: "smartcut", isAllowed: false },
  // 老字段名兼容路径
  { source: "style", target: "image", allowed: true }
];
const typeOf = (id: string) => id.split("_")[0];
const edge = (source: string, target: string) => ({
  id: `${source}->${target}`, source, target,
  data: { order: 1 }
});

describe("connectionVerdict", () => {
  it("规则允许的连接放行", () => {
    expect(connectionVerdict(rules, [], "image_1", "video_1", typeOf)).toEqual({ ok: true });
  });

  it("规则拒绝的连接给出类型对原因", () => {
    const verdict = connectionVerdict(rules, [], "text_1", "smartcut_1", typeOf);
    expect(verdict?.ok).toBe(false);
    expect(verdict?.reason).toContain("text");
  });

  it("规则表里没有这一对 → 拒绝", () => {
    expect(connectionVerdict(rules, [], "smartcut_1", "text_1", typeOf)?.ok).toBe(false);
  });

  it("老字段名的规则同样生效", () => {
    expect(connectionVerdict(rules, [], "style_1", "image_1", typeOf)).toEqual({ ok: true });
  });

  it("自连永远拒绝（与规则表无关）", () => {
    expect(connectionVerdict(rules, [], "video_1", "video_1", typeOf)?.ok).toBe(false);
  });

  it("重复连接拒绝（规则允许也不行）", () => {
    const verdict = connectionVerdict(rules, [edge("image_1", "video_1")], "image_1", "video_1", typeOf);
    expect(verdict?.ok).toBe(false);
  });

  it("规则表未加载 → 不表态（服务端终审兜底）", () => {
    expect(connectionVerdict([], [], "image_1", "video_1", typeOf)).toBeNull();
    expect(connectionVerdict(undefined, [], "image_1", "video_1", typeOf)).toBeNull();
  });

  it("自连/重复在规则表未加载时也拒绝（结构性真理不依赖配置）", () => {
    expect(connectionVerdict(undefined, [], "x_1", "x_1", typeOf)?.ok).toBe(false);
  });
});
