import { describe, expect, it } from "vitest";
import { ErrorCode } from "@tabtv/api-client";
import { isTerminalStatus } from "~/utils/asyncState";
import {
  GATE_AWAITING,
  gateBlockedReason,
  gateDecisionText,
  gateDuplicateOf,
  gateErrorDetails,
  gateErrorText,
  gateFormatBudget,
  gateFormatFen,
  gateFormatSpend,
  gateIsAwaiting,
  gateMissingOverrides,
  gateOverrideLabel,
  gateOverrideShort,
  gatePromptPreview,
  gateRecordTitle,
  gateRemainingText,
  gateSpecFormula,
  gateSpecText
} from "~/utils/gate";
import type { GateSpec } from "~/utils/gate";

/** `useApi` 抛出的错误形状：`createError({ statusCode, message, data: { code, details } })`。 */
function apiError(code: number, message = "", details?: unknown) {
  return Object.assign(new Error(message), { data: { code, details } });
}

type Blockable = NonNullable<Parameters<typeof gateBlockedReason>[0]>;
const waiting: Blockable = { decision: undefined, generationStatus: GATE_AWAITING, requiredOverrides: [] };

describe("付费闸门：状态词", () => {
  it("只有 awaiting_approval 是「等待批准」", () => {
    expect(gateIsAwaiting("awaiting_approval")).toBe(true);
    for (const other of ["queued", "running", "success", "failed", "cancelled", "unknown", "", undefined, null]) {
      expect(gateIsAwaiting(other)).toBe(false);
    }
  });

  it("等待批准不是终态：任务还活着，只是在等人（终态会让轮询 / 对账把它当成已落定）", () => {
    expect(isTerminalStatus(GATE_AWAITING)).toBe(false);
  });
});

describe("付费闸门：金额", () => {
  it("分 → 元，两位小数", () => {
    expect(gateFormatFen(150)).toBe("¥1.50");
    expect(gateFormatFen(5)).toBe("¥0.05");
    expect(gateFormatFen(12345)).toBe("¥123.45");
  });

  it("0 / 空 / 非法 = 没设单价，不能写成 ¥0.00（那会让人以为这次一定免费）", () => {
    for (const value of [0, -3, Number.NaN, undefined, null]) expect(gateFormatFen(value)).toBe("未设单价");
  });

  it("已批准的花费：0 就是 ¥0.00（今天还没花钱），不是「未设单价」；空 / 负 / 非法也按 0", () => {
    expect(gateFormatSpend(0)).toBe("¥0.00");
    expect(gateFormatSpend(6)).toBe("¥0.06");
    expect(gateFormatSpend(12345)).toBe("¥123.45");
    for (const value of [-3, Number.NaN, undefined, null]) expect(gateFormatSpend(value)).toBe("¥0.00");
  });

  it("预算 0 = 不限", () => {
    expect(gateFormatBudget(0)).toBe("不限");
    expect(gateFormatBudget(undefined)).toBe("不限");
    expect(gateFormatBudget(5000)).toBe("¥50.00");
  });
});

describe("付费闸门：放行项与批准条件", () => {
  it("放行项的短名与说明；词表外原样返回", () => {
    expect(gateOverrideShort("lint")).toBe("机检");
    expect(gateOverrideShort("council")).toBe("评审会");
    expect(gateOverrideShort("other")).toBe("other");
    expect(gateOverrideLabel("lint")).toContain("机检");
    expect(gateOverrideLabel("council")).toContain("评审会");
    expect(gateOverrideLabel("other")).toBe("other");
  });

  it("还缺哪些放行项：必需的减去已勾选的", () => {
    expect(gateMissingOverrides({ requiredOverrides: ["lint", "council"] }, ["lint"])).toEqual(["council"]);
    expect(gateMissingOverrides({ requiredOverrides: ["lint"] }, ["lint", "council"])).toEqual([]);
    expect(gateMissingOverrides({ requiredOverrides: [] }, [])).toEqual([]);
    expect(gateMissingOverrides({} as never, [])).toEqual([]); // 服务端漏了字段也不炸
  });

  it("决定的文案", () => {
    expect(gateDecisionText("approved")).toBe("已批准");
    expect(gateDecisionText("rejected")).toBe("已驳回");
    expect(gateDecisionText("expired")).toBe("已过期");
    expect(gateDecisionText(undefined)).toBe("");
    expect(gateDecisionText("x")).toBe("x");
  });

  it("批准按钮：没有问题 → 可点（空串）", () => {
    expect(gateBlockedReason(waiting, [])).toBe("");
  });

  it("批准按钮：还没加载 / 已有决定 / 任务已不在等待批准 → 不可点并说明原因", () => {
    expect(gateBlockedReason(undefined, [])).toBe("正在加载");
    expect(gateBlockedReason({ ...waiting, decision: "approved" }, [])).toContain("已批准");
    expect(gateBlockedReason({ ...waiting, decision: "expired" }, [])).toContain("已过期");
    expect(gateBlockedReason({ ...waiting, generationStatus: "cancelled" }, [])).toContain("已经不在等待批准");
  });

  it("批准按钮：放行项没勾齐不可点，说清缺哪些；勾齐才放开", () => {
    const record = { ...waiting, requiredOverrides: ["lint", "council"] as ("lint" | "council")[] };
    expect(gateBlockedReason(record, [])).toBe("请先勾选：机检、评审会");
    expect(gateBlockedReason(record, ["lint"])).toBe("请先勾选：评审会");
    expect(gateBlockedReason(record, ["lint", "council"])).toBe("");
  });
});

describe("付费闸门：自动取消倒计时", () => {
  const now = Date.parse("2026-11-29T10:00:00Z");
  const at = (ms: number) => new Date(now + ms).toISOString();

  it("按小时 / 分钟 / 不足一分钟给出人话", () => {
    expect(gateRemainingText(at(90 * 60_000), now)).toBe("1 小时 30 分后自动取消");
    expect(gateRemainingText(at(120 * 60_000), now)).toBe("2 小时后自动取消");
    expect(gateRemainingText(at(5 * 60_000 + 20_000), now)).toBe("5 分钟后自动取消");
    expect(gateRemainingText(at(30_000), now)).toBe("不到 1 分钟后自动取消");
  });

  it("到期 / 已过 → 即将自动取消；解析不了 → 空（界面不显示这一项）", () => {
    expect(gateRemainingText(at(0), now)).toBe("已到期，即将自动取消");
    expect(gateRemainingText(at(-5 * 60_000), now)).toBe("已到期，即将自动取消");
    expect(gateRemainingText("不是时间", now)).toBe("");
    expect(gateRemainingText(undefined, now)).toBe("");
  });
});

describe("付费闸门：错误翻成人话", () => {
  it("内容变了（40902）：叫用户重新打开，而不是让他再点一次批准", () => {
    expect(gateErrorText(apiError(ErrorCode.VERSION_CONFLICT, "任务内容已变化"))).toContain("已经变了");
  });

  it("状态已被处理（40905）", () => {
    expect(gateErrorText(apiError(ErrorCode.INVALID_STATE_TRANSITION))).toContain("已经被处理过");
  });

  it("缺放行确认（42290）：列出缺哪些", () => {
    const cause = apiError(ErrorCode.GATE_OVERRIDE_REQUIRED, "", { missing: ["lint", "council"] });
    expect(gateErrorText(cause)).toBe("还缺放行确认：机检、评审会。");
    expect(gateErrorText(apiError(ErrorCode.GATE_OVERRIDE_REQUIRED))).toBe("还缺放行确认。");
  });

  it("超预算（42208 + gate_over_budget）说今日预算；别的配额错误用服务端自己的话", () => {
    expect(gateErrorText(apiError(ErrorCode.QUOTA_EXCEEDED, "x", { reason: "gate_over_budget" }))).toContain("今日预算");
    expect(gateErrorText(apiError(ErrorCode.QUOTA_EXCEEDED, "积分不足"))).toBe("积分不足");
  });

  it("同内容进行中（40990）", () => {
    expect(gateErrorText(apiError(ErrorCode.GATE_DUPLICATE_LIVE))).toContain("不会重复提交");
  });

  it("其余：服务端 message > 兜底文案；非对象也不炸", () => {
    expect(gateErrorText(apiError(50000, "服务器开小差了"))).toBe("服务器开小差了");
    expect(gateErrorText(apiError(50000, "  "), "兜底")).toBe("兜底");
    expect(gateErrorText(undefined)).toBe("操作失败，请稍后再试");
    expect(gateErrorText("字符串")).toBe("操作失败，请稍后再试");
  });

  it("details 取不到返回空对象（数组、字符串、null 都不算）", () => {
    expect(gateErrorDetails(apiError(1, "", { a: 1 }))).toEqual({ a: 1 });
    expect(gateErrorDetails(apiError(1, "", [1]))).toEqual({});
    expect(gateErrorDetails(apiError(1, "", "x"))).toEqual({});
    expect(gateErrorDetails(apiError(1))).toEqual({});
    expect(gateErrorDetails(null)).toEqual({});
  });
});

describe("付费闸门：受理时撞上同内容进行中", () => {
  it("取出已有任务的号与状态，界面据此引导去批准那一个", () => {
    const cause = apiError(ErrorCode.GATE_DUPLICATE_LIVE, "", { existingId: "123", existingState: "awaiting_approval" });
    expect(gateDuplicateOf(cause)).toEqual({ id: "123", state: "awaiting_approval" });
  });

  it("details 缺失也认得出这是同内容进行中（id / state 为空串）", () => {
    expect(gateDuplicateOf(apiError(ErrorCode.GATE_DUPLICATE_LIVE))).toEqual({ id: "", state: "" });
  });

  it("别的错误不是它", () => {
    expect(gateDuplicateOf(apiError(ErrorCode.VERSION_CONFLICT))).toBeUndefined();
    expect(gateDuplicateOf(new Error("网络错误"))).toBeUndefined();
  });
});

describe("付费闸门：列表文案", () => {
  it("标题：结果类型 · 模型", () => {
    expect(gateRecordTitle({ resultType: "video", modelCode: "kling", operationCode: "t2v" })).toBe("视频 · kling");
    expect(gateRecordTitle({ resultType: "weird", modelCode: "m", operationCode: "o" })).toBe("weird · m");
  });

  it("提示词预览：折叠空白、超长截断", () => {
    expect(gatePromptPreview("  一只\n\n太行犬   开口  ")).toBe("一只 太行犬 开口");
    expect(gatePromptPreview("a".repeat(60), 10)).toBe(`${"a".repeat(10)}…`);
    expect(gatePromptPreview(undefined)).toBe("");
  });
});

/** 一份「5 秒 / 1 条 / 每秒 6 分」的规格；`over` 覆盖其中几项。 */
const specOf = (over: Partial<GateSpec> = {}): GateSpec => ({
  durationSec: 5, count: 1, priceUnit: "per_second", units: 5, fenPerUnit: 6, ...over
});
/** 旧记录（M2b 之前受理的）读出来的规格：全是零值。 */
const LEGACY_SPEC: GateSpec = { durationSec: 0, count: 0, priceUnit: "", units: 0, fenPerUnit: 0 };

describe("付费闸门：规格一行", () => {
  it("时长 · 条数 · 画幅 · 清晰度 · 音频", () => {
    expect(gateSpecText(specOf({ aspectRatio: "9:16", resolution: "720p", audio: false }), "video"))
      .toBe("5 秒 · 1 条 · 9:16 · 720p · 无音频");
    expect(gateSpecText(specOf({ audio: true }), "video")).toBe("5 秒 · 1 条 · 含音频");
  });

  it("参数里没写的画幅 / 清晰度 / 音频不显示：不替上游编默认值", () => {
    expect(gateSpecText(specOf(), "video")).toBe("5 秒 · 1 条");
  });

  it("没有时长概念的类型不写时长；条数的量词按类型，词表外兜底「个」", () => {
    expect(gateSpecText(specOf({ durationSec: 0, count: 4, priceUnit: "per_image", units: 4 }), "image")).toBe("4 张");
    expect(gateSpecText(specOf({ durationSec: 0, count: 2 }), "audio")).toBe("2 条");
    expect(gateSpecText(specOf({ durationSec: 0 }), "weird")).toBe("1 个");
    expect(gateSpecText(specOf(), undefined)).toBe("5 秒 · 1 个");
  });

  it("旧记录没有规格（条数为 0）或没带规格：返回空串，整行不显示，不拿默认值充数", () => {
    expect(gateSpecText(LEGACY_SPEC, "video")).toBe("");
    expect(gateSpecText(undefined, "video")).toBe("");
    expect(gateSpecText(null)).toBe("");
  });
});

describe("付费闸门：计价算式", () => {
  it("数量 × 单价 = 总价，量词跟着计价单位走", () => {
    expect(gateSpecFormula(specOf(), 30)).toBe("5 秒 × ¥0.06 / 秒 = ¥0.30");
    expect(gateSpecFormula(specOf({ priceUnit: "per_image", count: 4, units: 4, fenPerUnit: 20 }), 80))
      .toBe("4 张 × ¥0.20 / 张 = ¥0.80");
    expect(gateSpecFormula(specOf({ priceUnit: "per_time", units: 1, fenPerUnit: 100 }), 100))
      .toBe("1 次 × ¥1.00 / 次 = ¥1.00");
    expect(gateSpecFormula(specOf({ priceUnit: "per_kchar", units: 3, fenPerUnit: 10 }), 30))
      .toBe("3 千字 × ¥0.10 / 千字 = ¥0.30");
  });

  it("算式对不上总价就不写：总价被封顶时，宁可没有算式也不能写一个错的", () => {
    expect(gateSpecFormula(specOf(), 31)).toBe("");
    expect(gateSpecFormula(specOf({ units: 2 ** 30, fenPerUnit: 2 ** 40 }), 1_000_000_000_000)).toBe("");
    expect(gateSpecFormula(specOf(), undefined)).toBe("");
  });

  it("没设单价 / 没有计价单位 / 未知单位 / 没有规格：都没有算式（没设单价另有「未设单价」提示）", () => {
    expect(gateSpecFormula(specOf({ fenPerUnit: 0 }), 0)).toBe("");
    expect(gateSpecFormula(specOf({ priceUnit: "" }), 30)).toBe("");
    expect(gateSpecFormula(specOf({ priceUnit: "per_banana" }), 30)).toBe("");
    expect(gateSpecFormula(specOf({ units: 0 }), 0)).toBe("");
    expect(gateSpecFormula(LEGACY_SPEC, 0)).toBe("");
    expect(gateSpecFormula(undefined, 30)).toBe("");
  });
});
