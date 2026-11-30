import { describe, expect, it } from "vitest";
import {
  SPLIT_DEFAULT, SPLIT_MAX, SPLIT_MIN, WORKBENCH_PREF_KEY, WORKBENCH_SPLIT_KEY,
  classicCanvasPath, classicChatPath, clampSplit, embedCanvasPath, isEmbedQuery,
  readSplit, readWorkbenchPref, workbenchPath, workbenchRedirect, writeSplit, writeWorkbenchPref
} from "./workbench";

function mem(initial: Record<string, string> = {}) {
  const data = { ...initial };
  return { data, getItem: (k: string) => data[k] ?? null, setItem: (k: string, v: string) => { data[k] = v; } };
}

describe("路径", () => {
  it("工作台带会话与节点", () => {
    expect(workbenchPath("p1")).toBe("/video/workbench/p1");
    expect(workbenchPath("p1", { sessionId: "123", nodeIds: ["a", "b"] })).toBe("/video/workbench/p1?session=123&node=a,b");
  });
  it("节点 ID 只收安全字符", () => {
    expect(workbenchPath("p1", { nodeIds: ["ok", "../x", "a b"] })).toBe("/video/workbench/p1?node=ok");
  });
  it("嵌入的画布地址带 embed=1", () => {
    expect(embedCanvasPath("p1")).toBe("/video/canvas/p1?embed=1");
    expect(embedCanvasPath("p1", ["n1"])).toBe("/video/canvas/p1?node=n1&embed=1");
  });
  it("classic 地址不会被重定向规则拦", () => {
    const canvas = classicCanvasPath("p1", "9");
    expect(canvas).toBe("/video/canvas/p1?session=9&classic=1");
    expect(workbenchRedirect("/video/canvas/p1", { session: "9", classic: "1" }, true)).toBeNull();
    expect(classicChatPath("p1")).toBe("/video/chat/p1?classic=1");
    expect(workbenchRedirect("/video/chat/p1", { classic: "1" }, true)).toBeNull();
  });
});

describe("重定向", () => {
  it("对话页一律走工作台，保留会话与节点", () => {
    expect(workbenchRedirect("/video/chat/p1", {}, true)).toBe("/video/workbench/p1");
    expect(workbenchRedirect("/video/chat/p1", { session: "5" }, true)).toBe("/video/workbench/p1?session=5");
  });
  it("画布页一律走工作台：带会话的保留会话与节点，直接开项目的也进（新手先对话，要手搭走全屏画布）", () => {
    expect(workbenchRedirect("/video/canvas/p1", { session: "5", node: "a,b" }, true)).toBe("/video/workbench/p1?session=5&node=a,b");
    expect(workbenchRedirect("/video/canvas/p1", {}, true)).toBe("/video/workbench/p1");
    expect(workbenchRedirect("/video/canvas/p1", { classic: "1" }, true)).toBeNull();
  });
  it("嵌入模式放行（否则 iframe 套娃）", () => {
    expect(isEmbedQuery({ embed: "1" })).toBe(true);
    expect(workbenchRedirect("/video/canvas/p1", { session: "5", embed: "1" }, true)).toBeNull();
  });
  it("开关关掉、别的路由、非法会话都不改写", () => {
    expect(workbenchRedirect("/video/chat/p1", {}, false)).toBeNull();
    expect(workbenchRedirect("/video/projects", {}, true)).toBeNull();
    expect(workbenchRedirect("/video/canvas/p1/extra", { session: "5" }, true)).toBeNull();
    expect(workbenchRedirect("/video/canvas/p1", { session: "abc" }, false)).toBeNull();
    expect(workbenchRedirect("/video/canvas/p1", { session: "abc" }, true)).toBe("/video/workbench/p1"); // 非法会话号丢掉，工作台照开
  });
});

describe("偏好与分栏", () => {
  it("工作台默认开，只有明确存 0 才关", () => {
    expect(readWorkbenchPref(undefined)).toBe(true);
    expect(readWorkbenchPref(mem())).toBe(true);
    const s = mem();
    writeWorkbenchPref(s, false);
    expect(s.data[WORKBENCH_PREF_KEY]).toBe("0");
    expect(readWorkbenchPref(s)).toBe(false);
    writeWorkbenchPref(s, true);
    expect(readWorkbenchPref(s)).toBe(true);
  });
  it("分栏比例夹在范围内，坏值回默认", () => {
    expect(clampSplit(0.01)).toBe(SPLIT_MIN);
    expect(clampSplit(0.99)).toBe(SPLIT_MAX);
    expect(clampSplit(Number.NaN)).toBe(SPLIT_DEFAULT);
    expect(readSplit(undefined)).toBe(SPLIT_DEFAULT);
    expect(readSplit(mem({ [WORKBENCH_SPLIT_KEY]: "x" }))).toBe(SPLIT_DEFAULT);
    const s = mem();
    writeSplit(s, 0.5);
    expect(readSplit(s)).toBe(0.5);
  });
});
