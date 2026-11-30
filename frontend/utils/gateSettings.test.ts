import { describe, expect, it } from "vitest";
import {
  approveOf, buildPolicyRows, changedSettings, criticsFromSetting, criticsToSetting, fenToYuan, modeOf, needsApproval,
  policyBody, policyDirty, secretStatus, yuanToFen
} from "./gateSettings";

const models = [
  { code: "txt1", name: "文本一", domain: "text", status: "enabled" },
  { code: "vid_off", name: "视频停用", domain: "video", status: "disabled" },
  { code: "vid_on", name: "视频启用", domain: "video", status: "enabled" },
  { code: "taihang_council", name: "评审会", domain: "text", status: "enabled" },
  { code: "img1", name: "图片", domain: "image", status: "enabled" }
];

describe("金额换算", () => {
  it("元 ↔ 分，四舍五入，坏值当 0，夹在上限内", () => {
    expect(yuanToFen(1.23)).toBe(123);
    expect(yuanToFen(0.1 + 0.2)).toBe(30);
    expect(yuanToFen(null)).toBe(0);
    expect(yuanToFen(-5)).toBe(0);
    expect(yuanToFen(Number.NaN)).toBe(0);
    expect(yuanToFen(1e12)).toBe(100_000_000);
    expect(fenToYuan(250)).toBe(2.5);
    expect(fenToYuan(undefined)).toBe(0);
  });
});

describe("策略模式", () => {
  it("approve 三态来回一致", () => {
    for (const a of [true, false, null] as const) expect(approveOf(modeOf(a))).toBe(a);
  });
  it("按默认时视频要批准、其余免", () => {
    expect(needsApproval({ mode: "default", domain: "video" })).toBe(true);
    expect(needsApproval({ mode: "default", domain: "image" })).toBe(false);
    expect(needsApproval({ mode: "no", domain: "video" })).toBe(false);
    expect(needsApproval({ mode: "yes", domain: "text" })).toBe(true);
  });
});

describe("buildPolicyRows", () => {
  it("评审会占位模型不出现；启用的视频在前、停用的在后；没策略的行全默认", () => {
    const rows = buildPolicyRows(models, [{ modelCode: "vid_on", approve: false, fenPerUnit: 0, requireCouncil: true }]);
    expect(rows.map(r => r.code)).toEqual(["vid_on", "img1", "txt1", "vid_off"]);
    expect(rows[0]).toMatchObject({ mode: "no", yuan: 0, requireCouncil: true, saved: true });
    expect(rows[1]).toMatchObject({ mode: "default", saved: false, requireCouncil: false });
  });
  it("策略指向已不在目录里的模型时仍保留一行", () => {
    const rows = buildPolicyRows(models, [{ modelCode: "gone", approve: true, fenPerUnit: 150, requireCouncil: false }]);
    const gone = rows.find(r => r.code === "gone");
    expect(gone).toMatchObject({ mode: "yes", yuan: 1.5, enabled: false, saved: true });
  });
  it("保存的请求体：元换成分", () => {
    const [row] = buildPolicyRows(models, []);
    row.mode = "yes";
    row.yuan = 0.35;
    expect(policyBody(row)).toEqual({ approve: true, fenPerUnit: 35, requireCouncil: false });
  });
});

describe("policyDirty", () => {
  const saved = { modelCode: "vid_on", approve: null, fenPerUnit: 100, requireCouncil: false };
  it("与已保存一致不算改动；没保存过且全默认也不算", () => {
    const [row] = buildPolicyRows(models, [saved]);
    expect(policyDirty(row, saved)).toBe(false);
    expect(policyDirty({ ...row, saved: false, yuan: 0 }, undefined)).toBe(false);
  });
  it("改了任何一项都算", () => {
    const [row] = buildPolicyRows(models, [saved]);
    expect(policyDirty({ ...row, yuan: 2 }, saved)).toBe(true);
    expect(policyDirty({ ...row, requireCouncil: true }, saved)).toBe(true);
    expect(policyDirty({ ...row, mode: "no" }, saved)).toBe(true);
    expect(policyDirty({ ...row, saved: false, mode: "yes" }, undefined)).toBe(true);
  });
});

describe("changedSettings", () => {
  const items = [
    { key: "gate.expire_hours", value: 24 },
    { key: "council.rounds", value: 3 },
    { key: "council.agentgo_token", value: "••••beef" },
    { key: "other.key", value: 1 }
  ];
  const keys = ["gate.expire_hours", "council.rounds", "council.agentgo_token"];
  it("只带改过的键；清单外的键不碰", () => {
    const form = { "gate.expire_hours": 48, "council.rounds": 3, "other.key": 9 };
    expect(changedSettings(items, form, keys)).toEqual({ "gate.expire_hours": 48 });
  });
  it("令牌：没键入就不提交，绝不把读回的掩码写回去", () => {
    const form = { "council.agentgo_token": "••••beef" };
    expect(changedSettings(items, form, keys, [{ key: "council.agentgo_token", typed: "  ", clear: false }])).toEqual({});
  });
  it("令牌：键入新值提交（去首尾空白）；点清除提交空串，清除优先", () => {
    const s = (typed: string, clear: boolean) => [{ key: "council.agentgo_token", typed, clear }];
    expect(changedSettings(items, {}, keys, s(" tok-1 ", false))).toEqual({ "council.agentgo_token": "tok-1" });
    expect(changedSettings(items, {}, keys, s("tok-1", true))).toEqual({ "council.agentgo_token": "" });
  });
});

describe("其他", () => {
  it("密钥状态词只说有没有与尾号", () => {
    expect(secretStatus("••••beef")).toBe("已设置（••••beef）");
    expect(secretStatus("")).toBe("未设置");
    expect(secretStatus(undefined)).toBe("未设置");
  });
  it("评审角色：按内置顺序、过滤陌生名字；空值回退全选", () => {
    expect(criticsFromSetting("审片员,导演,编剧,路人")).toEqual(["编剧", "导演", "审片员"]);
    expect(criticsFromSetting("导演")).toEqual(["导演"]);
    expect(criticsFromSetting("")).toEqual(["编剧", "导演", "审片员"]);
    expect(criticsFromSetting(undefined)).toEqual(["编剧", "导演", "审片员"]);
    expect(criticsToSetting(["审片员", "导演", "编剧"])).toBe("编剧,导演,审片员");
    expect(criticsToSetting([])).toBe("");
  });
});
