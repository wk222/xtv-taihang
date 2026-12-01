import { describe, expect, it } from "vitest";
import { computeDirtyNodeIds } from "~/utils/canvasDirty";

const T0 = Date.parse("2026-01-01T10:00:00Z");
const iso = (ms: number) => new Date(ms).toISOString();

function genNode(id: string, generatedAtMs: number, paramsEditedAt?: number) {
  return {
    id,
    data: {
      generation: { status: "success", updatedAt: iso(generatedAtMs) },
      ...(paramsEditedAt ? { paramsEditedAt } : {})
    }
  };
}

function textNode(id: string, paramsEditedAt?: number) {
  return { id, data: { ...(paramsEditedAt ? { paramsEditedAt } : {}) } };
}

const edge = (source: string, target: string) => ({ source, target });

describe("computeDirtyNodeIds", () => {
  it("上游在下游生成之后重新生成 → 下游脏", () => {
    const nodes = [genNode("up", T0 + 2000), genNode("down", T0 + 1000)];
    expect([...computeDirtyNodeIds(nodes, [edge("up", "down")])]).toEqual(["down"]);
  });

  it("上游在下游生成之前完成 → 下游干净", () => {
    const nodes = [genNode("up", T0 + 500), genNode("down", T0 + 1000)];
    expect(computeDirtyNodeIds(nodes, [edge("up", "down")]).size).toBe(0);
  });

  it("上游只改了参数没重生成 → 下游照样脏（流水线配置已不一致）", () => {
    const nodes = [genNode("up", T0, T0 + 3000), genNode("down", T0 + 1000)];
    expect(computeDirtyNodeIds(nodes, [edge("up", "down")]).has("down")).toBe(true);
  });

  it("链式传播：隔代祖先的变化一样弄脏下游", () => {
    const nodes = [genNode("a", T0 + 2000), genNode("b", T0 + 1000), genNode("c", T0 + 1500)];
    const edges = [edge("a", "b"), edge("b", "c")];
    const dirty = computeDirtyNodeIds(nodes, edges);
    expect(dirty.has("b")).toBe(true);
    // c 生成于 1500，b 生成于 1000（干净），但 a 2000 晚于 c 的 1500 → 隔代脏
    expect(dirty.has("c")).toBe(true);
  });

  it("菱形汇聚：任一上游分支变脏即传播", () => {
    const nodes = [
      genNode("left", T0),
      genNode("right", T0 + 2000),
      genNode("join", T0 + 1000)
    ];
    const dirty = computeDirtyNodeIds(nodes, [edge("left", "join"), edge("right", "join")]);
    expect(dirty.has("join")).toBe(true);
  });

  it("成环不死循环", () => {
    const nodes = [genNode("a", T0), genNode("b", T0 + 1000)];
    const dirty = computeDirtyNodeIds(nodes, [edge("a", "b"), edge("b", "a")]);
    // a 生成于 T0，b 生成于 T0+1000 → b 的变化晚于 a → a 脏；b 的上溯里 a 变于 T0 不晚于 b 的生成 → b 不脏
    expect(dirty.has("a")).toBe(true);
    expect(dirty.has("b")).toBe(false);
  });

  it("断开边后不再传播", () => {
    const nodes = [genNode("up", T0 + 2000), genNode("down", T0 + 1000)];
    expect(computeDirtyNodeIds(nodes, []).size).toBe(0);
  });

  it("从未成功生成的节点不脏（没有产出就无所谓过期）", () => {
    const nodes = [
      genNode("up", T0 + 2000),
      { id: "down", data: { generation: { status: "failed" as const } } }
    ];
    expect(computeDirtyNodeIds(nodes, [edge("up", "down")]).size).toBe(0);
  });

  it("文本节点（无生成）作为上游：内容编辑即物料变化", () => {
    const nodes = [textNode("prompt", T0 + 2000), genNode("down", T0 + 1000)];
    expect(computeDirtyNodeIds(nodes, [edge("prompt", "down")]).has("down")).toBe(true);
  });

  it("上游时间戳缺失/坏值时不误判也不崩", () => {
    const nodes = [
      { id: "up", data: { generation: { status: "success" as const, updatedAt: "not-a-date" } } },
      genNode("down", T0)
    ];
    expect(computeDirtyNodeIds(nodes, [edge("up", "down")]).size).toBe(0);
  });
});
