import { describe, expect, it } from "vitest";
import { findFreeNodePosition } from "~/utils/canvas";

function box(x: number, y: number, w = 340, h = 260) {
  return { position: { x, y }, width: w, size: { w, h } };
}

describe("findFreeNodePosition", () => {
  it("空画布落在左上角第一格", () => {
    expect(findFreeNodePosition([])).toEqual({ x: 180, y: 100 });
  });

  it("行优先：第一格被占后往右排，而不是往下开新行", () => {
    const pos = findFreeNodePosition([box(180, 100)]);
    expect(pos.y).toBe(100);
    expect(pos.x).toBe(180 + 420);
  });

  it("一行排满 5 列才换行", () => {
    const row = [0, 1, 2, 3, 4].map(col => box(180 + col * 420, 100));
    const pos = findFreeNodePosition(row);
    expect(pos).toEqual({ x: 180, y: 100 + 380 });
  });

  it("用户拖过的节点也算障碍：序号格被占就跳过", () => {
    // 拖一个节点到第二格位置（偏离网格也算），第一格仍空 → 落第一格。
    const pos = findFreeNodePosition([box(610, 95)]);
    expect(pos).toEqual({ x: 180, y: 100 });
  });

  it("与偏离网格的障碍物保持间距：碰撞就往下一格", () => {
    // 障碍物压在第一格上（位置稍微偏一点，测试碰撞判定不是简单的格子相等）。
    const pos = findFreeNodePosition([box(190, 110)]);
    expect(pos).not.toEqual({ x: 180, y: 100 });
    expect(pos).toEqual({ x: 180 + 420, y: 100 });
  });

  it("高节点占两行的位置时，下一行该列被挡住", () => {
    // 第一列一个高 600 的节点：第二行第一列与它垂直重叠，应落到第二行第二列。
    const tall = box(180, 100, 340, 600);
    const row1 = [1, 2, 3, 4].map(col => box(180 + col * 420, 100));
    const pos = findFreeNodePosition([tall, ...row1]);
    expect(pos).toEqual({ x: 180 + 420, y: 100 + 380 });
  });
});
