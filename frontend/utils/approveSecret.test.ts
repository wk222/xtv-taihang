import { describe, expect, it } from "vitest";
import { APPROVE_SECRET_KEY, needsApproveHeader, readApproveSecret, writeApproveSecret } from "./approveSecret";

function memStorage() {
  const m = new Map<string, string>();
  return {
    getItem: (k: string) => m.get(k) ?? null,
    setItem: (k: string, v: string) => void m.set(k, v),
    removeItem: (k: string) => void m.delete(k)
  };
}

describe("needsApproveHeader（与后端 needsApproveSecret 同一套规则）", () => {
  const cases: Array<[string, string, boolean]> = [
    ["POST", "/api/v1/generations/123/approve", true],
    ["POST", "/api/v1/generations/123/reject", true],
    ["POST", "/api/v1/generations/123/approve/", true],
    ["POST", "/api/v1/generations/123/approve?x=1", true],
    ["PUT", "/api/v1/gate/policies/m1", true],
    ["DELETE", "/api/v1/gate/policies/m1", true],
    ["PUT", "/api/v1/settings", true],
    ["PUT", "/api/v1/settings/", true],
    ["GET", "/api/v1/gate/pending", false],
    ["GET", "/api/v1/gate/config", false],
    ["GET", "/api/v1/settings", false],
    ["GET", "/api/v1/generations/123/gate", false],
    ["POST", "/api/v1/generations", false],
    ["POST", "/api/v1/generations/estimate", false],
    ["POST", "/api/v1/projects", false],
    ["POST", "/api/v1/ext/tools/xtv_generate", false],
    ["POST", "/api/v1/settings/storage/test", false],
    ["POST", "/generations/1/approve", false]
  ];
  for (const [method, path, want] of cases) {
    it(`${method} ${path} → ${want}`, () => expect(needsApproveHeader(method, path)).toBe(want));
  }
  it("方法大小写不敏感", () => expect(needsApproveHeader("put", "/api/v1/settings")).toBe(true));
});

describe("口令存取", () => {
  it("没存过是空串；存了能读；存空串等于清除", () => {
    const s = memStorage();
    expect(readApproveSecret(s)).toBe("");
    writeApproveSecret("abc", s);
    expect(readApproveSecret(s)).toBe("abc");
    expect(s.getItem(APPROVE_SECRET_KEY)).toBe("abc");
    writeApproveSecret("", s);
    expect(readApproveSecret(s)).toBe("");
  });
  it("存储不可用时不抛错", () => {
    const bad = { getItem: () => { throw new Error("denied"); }, setItem: () => { throw new Error("denied"); }, removeItem: () => { throw new Error("denied"); } };
    expect(readApproveSecret(bad)).toBe("");
    expect(() => writeApproveSecret("x", bad)).not.toThrow();
  });
});
