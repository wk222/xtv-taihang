import { describe, expect, it } from "vitest";
import type { CanvasNode } from "~/types/canvas";
import { cascadeDepths, planCascadeRuns } from "~/utils/canvasCascade";

const T0 = Date.parse("2026-03-09T10:00:00Z");
const HOUR = 3600_000;
const iso = (ms: number) => new Date(ms).toISOString();

// generation.updatedAt 是 ISO 串（服务端时间），paramsEditedAt 是 ms 数字（Date.now()）——
// 两个锚点口径不同，混用会造成脏判断静默失效
function genNode(
  id: string,
  nodeType: string,
  opts: {
    model?: string;
    successAtMs?: number;
    paramsEditedAtMs?: number;
    failed?: boolean;
  } = {}
) {
  return {
    id,
    data: {
      nodeType,
      params: { ...(opts.model ? { model: opts.model } : {}) },
      ...(opts.successAtMs
        ? { generation: { status: "success", generationId: "g", updatedAt: iso(opts.successAtMs) } }
        : opts.failed
          ? { generation: { status: "failed", updatedAt: iso(T0) } }
          : {}),
      ...(opts.paramsEditedAtMs ? { paramsEditedAt: opts.paramsEditedAtMs } : {})
    }
  } as CanvasNode;
}

const edge = (source: string, target: string, order = 1) => ({
  id: `${source}->${target}`, source, target, data: { order }
});

describe("cascadeDepths", () => {
  it("源节点深度 0，链式递增", () => {
    const depths = cascadeDepths(
      [genNode("t", "text"), genNode("v", "video"), genNode("v2", "video")],
      [edge("t", "v"), edge("v", "v2")]
    );
    expect(depths.get("t")).toBe(0);
    expect(depths.get("v")).toBe(1);
    expect(depths.get("v2")).toBe(2);
  });

  it("菱形汇聚取最长路径", () => {
    const depths = cascadeDepths(
      [genNode("a", "text"), genNode("b", "text"), genNode("c", "video"), genNode("d", "video")],
      [edge("a", "c"), edge("b", "c"), edge("a", "b"), edge("c", "d")]
    );
    expect(depths.get("c")).toBe(2); // a→b→c 是最长路径
    expect(depths.get("d")).toBe(3);
  });

  it("成环不死循环", () => {
    const depths = cascadeDepths(
      [genNode("a", "video"), genNode("b", "video")],
      [edge("a", "b"), edge("b", "a")]
    );
    expect(depths.get("a")).toBeDefined();
    expect(depths.get("b")).toBeDefined();
  });
});

describe("planCascadeRuns", () => {
  it("从没成功过的可跑节点进计划", () => {
    const plan = planCascadeRuns([genNode("v", "video", { model: "m1" })], []);
    expect(plan.run).toEqual(["v"]);
  });

  it("已成功且不脏的节点不进计划（增量语义）", () => {
    const nodes = [genNode("v", "video", { model: "m1", successAtMs: T0 })];
    expect(planCascadeRuns(nodes, []).run).toEqual([]);
  });

  it("失败过的节点进计划（断点重跑语义）", () => {
    const nodes = [genNode("v", "video", { model: "m1", failed: true })];
    expect(planCascadeRuns(nodes, []).run).toEqual(["v"]);
  });

  it("上游编辑后上游排在下游前", () => {
    const upstream = genNode("up", "video", { model: "m1", successAtMs: T0, paramsEditedAtMs: T0 + HOUR });
    const downstream = genNode("down", "video", { model: "m1", successAtMs: T0 + HOUR / 2 });
    const plan = planCascadeRuns([downstream, upstream], [edge("up", "down")]);
    expect(plan.run).toEqual(["up", "down"]);
  });

  it("下游生成晚于上游编辑则不脏、不进计划", () => {
    const upstream = genNode("up", "video", { model: "m1", successAtMs: T0, paramsEditedAtMs: T0 + HOUR / 2 });
    const downstream = genNode("down", "video", { model: "m1", successAtMs: T0 + HOUR });
    const plan = planCascadeRuns([upstream, downstream], [edge("up", "down")]);
    expect(plan.run).toEqual(["up"]); // 只有上游因自己编辑而脏
  });

  it("没选模型的脏节点进 unrunnable 不进 run", () => {
    const upstream = genNode("src", "text", { model: "m1", successAtMs: T0, paramsEditedAtMs: T0 + HOUR });
    const noModel = genNode("v", "video", { successAtMs: T0 + HOUR / 2 }); // 无 model
    const plan = planCascadeRuns([upstream, noModel], [edge("src", "v")]);
    expect(plan.run).not.toContain("v");
    expect(plan.unrunnable).toContain("v");
  });

  it("导演台/智能剪辑等非生成节点不进计划", () => {
    const plan = planCascadeRuns([genNode("d", "director"), genNode("s", "smartcut")], []);
    expect(plan.run).toEqual([]);
    expect(plan.unrunnable).toEqual([]);
  });

  it("隔代传播：三代链路全脏时顺序正确", () => {
    const a = genNode("a", "video", { model: "m1", successAtMs: T0, paramsEditedAtMs: T0 + 2 * HOUR });
    const b = genNode("b", "video", { model: "m1", successAtMs: T0 });
    const c = genNode("c", "video", { model: "m1", successAtMs: T0 });
    const plan = planCascadeRuns([c, b, a], [edge("a", "b"), edge("b", "c")]);
    expect(plan.run).toEqual(["a", "b", "c"]);
  });

  it("文本节点也是生成节点：脏的文案进计划且在视频前", () => {
    const text = genNode("t", "text", { model: "m1", successAtMs: T0, paramsEditedAtMs: T0 + HOUR });
    const video = genNode("v", "video", { model: "m1", successAtMs: T0 });
    const plan = planCascadeRuns([video, text], [edge("t", "v")]);
    expect(plan.run).toEqual(["t", "v"]);
  });
});
