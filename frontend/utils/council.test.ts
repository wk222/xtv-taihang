import { describe, expect, it } from "vitest";
import {
  COUNCIL_AGENTGO_MODEL,
  COUNCIL_FAILED_WATCH_MS,
  councilCoverageLegend,
  councilCoverageSegments,
  councilCurrentRound,
  councilDurationText,
  councilErrorText,
  councilFinalTitle,
  councilFinishedRounds,
  councilLintModeText,
  councilLintText,
  councilNoteText,
  councilOpinionText,
  councilPromptCoverage,
  councilRoundResult,
  councilRoundResultText,
  councilSettled,
  councilSpeakerText,
  councilStatusText,
  councilTone,
  councilVerdictText
} from "~/utils/council";
import type { CouncilRun } from "~/utils/council";
import { COUNCIL_MODEL_CODE, councilIsCouncilModel } from "~/utils/councilModel";

/**
 * 评审会前端纯函数的钉子（太行二开 M4）。判错的方向多半不会报错，只会让人看错：
 * 没过评审说成过了、评审之后追加的内容当成评审过的、失败原因丢了。
 */

const T0 = "2026-11-29T10:00:00Z";
const T1 = "2026-11-29T10:01:00Z";

function round(index: number, extra: Record<string, unknown> = {}) {
  return {
    index, planIn: "方案", planHash: "h", lint: { errors: [], warnings: [] }, opinions: [], passed: false,
    startedAt: T0, finishedAt: T1, ...extra
  };
}

function run(extra: Record<string, unknown> = {}): CouncilRun {
  return {
    id: "9", generationId: "7", status: "running", version: 1,
    config: { model: "council_chat", rounds: 3, critics: ["编剧", "导演"], maxParallel: 2, lintMode: "enforce" },
    input: "方案", rounds: [], finalText: "方案", lint: { errors: [], warnings: [] },
    startedAt: T0, updatedAt: T0, ...extra
  } as unknown as CouncilRun;
}

describe("评审会：是不是评审会节点", () => {
  it("只认评审会的模型码（大小写、空值都不算）", () => {
    expect(COUNCIL_MODEL_CODE).toBe("taihang_council");
    expect(councilIsCouncilModel("taihang_council")).toBe(true);
    for (const other of ["kling", "council_chat", "TAIHANG_COUNCIL", " taihang_council", "", undefined, null, 0]) {
      expect(councilIsCouncilModel(other)).toBe(false);
    }
  });
});

describe("评审会：基调与状态词", () => {
  it("四种状态各有各的基调；开完按结论分通过 / 未通过", () => {
    expect(councilTone({ status: "running", verdict: undefined })).toBe("running");
    expect(councilTone({ status: "cancelled", verdict: undefined })).toBe("cancel");
    expect(councilTone({ status: "failed", verdict: undefined })).toBe("fail");
    expect(councilTone({ status: "done", verdict: "READY" })).toBe("pass");
    expect(councilTone({ status: "done", verdict: "BLOCKED" })).toBe("block");
  });

  it("开完却没有结论（不该发生）：按未通过，绝不能显示成通过", () => {
    expect(councilTone({ status: "done", verdict: undefined })).toBe("block");
    expect(councilTone({ status: "done", verdict: "WHATEVER" as never })).toBe("block");
  });

  it("没开成（失败）的会，结论字段即使有值也不能当成通过", () => {
    expect(councilTone({ status: "failed", verdict: "READY" })).toBe("fail");
  });

  it("已经开完的轮数不算进行中的那一轮", () => {
    expect(councilFinishedRounds(run())).toBe(0);
    expect(councilFinishedRounds(run({ rounds: [round(1), round(2, { finishedAt: undefined })] }))).toBe(1);
    expect(councilFinishedRounds({ rounds: undefined } as unknown as CouncilRun)).toBe(0);
  });

  it("正在开第几轮：没开过是第 1 轮；最后一轮没结束就是它；都结束了是下一轮，但不超过上限", () => {
    expect(councilCurrentRound(run())).toBe(1);
    expect(councilCurrentRound(run({ rounds: [round(1)] }))).toBe(2);
    expect(councilCurrentRound(run({ rounds: [round(1), round(2, { finishedAt: undefined })] }))).toBe(2);
    // 最后一轮通过之后、收尾之前的一小会儿：不能显示成「第 4 轮」（上限是 3）
    expect(councilCurrentRound(run({ rounds: [round(1), round(2), round(3)] }))).toBe(3);
  });

  it("读不到轮数上限时按「已有轮数 + 1」，不出 NaN", () => {
    expect(councilCurrentRound({ rounds: [round(1)], config: undefined } as unknown as CouncilRun)).toBe(2);
    expect(councilCurrentRound({ rounds: [round(1)], config: { rounds: 0 } } as unknown as CouncilRun)).toBe(2);
    expect(councilCurrentRound({ rounds: undefined, config: undefined } as unknown as CouncilRun)).toBe(1);
  });

  it("一句话状态", () => {
    expect(councilStatusText(run())).toBe("评审中 · 第 1 轮");
    // 第一轮开完、第二轮还没记录：是第 2 轮，不是「已有 1 轮」
    expect(councilStatusText(run({ rounds: [round(1)] }))).toBe("评审中 · 第 2 轮");
    expect(councilStatusText(run({ rounds: [round(1), round(2, { finishedAt: undefined })] }))).toBe("评审中 · 第 2 轮");
    expect(councilStatusText(run({ status: "done", verdict: "READY", rounds: [round(1), round(2)] }))).toBe("评审通过 · 2 轮");
    expect(councilStatusText(run({ status: "done", verdict: "BLOCKED", rounds: [round(1), round(2), round(3)] }))).toBe("未通过评审 · 3 轮");
    expect(councilStatusText(run({ status: "cancelled" }))).toBe("评审已取消");
  });

  it("失败的会：准备阶段就被拒、或一轮都没开完 = 没开成；开了几轮才断的 = 中断", () => {
    expect(councilStatusText(run({ status: "failed", note: "not_started" }))).toBe("评审会没开成");
    expect(councilStatusText(run({ status: "failed" }))).toBe("评审会没开成");
    expect(councilStatusText(run({ status: "failed", rounds: [round(1), round(2, { finishedAt: undefined })] }))).toBe("评审中断 · 开了 1 轮");
    // 带着 not_started 标记时，即使（不该有地）有轮次也按没开成说
    expect(councilStatusText(run({ status: "failed", note: "not_started", rounds: [round(1)] }))).toBe("评审会没开成");
  });

  it("结论词只认 READY / BLOCKED", () => {
    expect(councilVerdictText("READY")).toBe("通过");
    expect(councilVerdictText("BLOCKED")).toBe("未通过");
    for (const other of ["", "ready", undefined, null, "X"]) expect(councilVerdictText(other)).toBe("");
  });

  it("结束原因：已知的翻成人话，词表外原样给，没有就是空串", () => {
    expect(councilNoteText("rounds_exhausted")).toContain("轮数用完");
    expect(councilNoteText("no_change")).toContain("没有改动方案");
    expect(councilNoteText("not_started")).toContain("准备阶段就被拒");
    expect(councilNoteText("future_reason")).toBe("future_reason");
    expect(councilNoteText("")).toBe("");
    expect(councilNoteText(undefined)).toBe("");
  });

  it("发言人：AgentGo 单独叫出来（不分大小写），空的写破折号，其余是模型编码", () => {
    expect(COUNCIL_AGENTGO_MODEL).toBe("agentgo");
    expect(councilSpeakerText("agentgo")).toBe("AgentGo 会话");
    expect(councilSpeakerText(" AgentGo ")).toBe("AgentGo 会话");
    expect(councilSpeakerText("council_chat")).toBe("council_chat");
    for (const empty of ["", "  ", undefined, null]) expect(councilSpeakerText(empty)).toBe("—");
  });
});

describe("评审会：机检严重度与定稿标题", () => {
  it("机检严重度：三档各有说法；词表外原样给；空的写破折号", () => {
    expect(councilLintModeText("enforce")).toContain("本轮不通过");
    expect(councilLintModeText("warn")).toContain("只提示");
    expect(councilLintModeText("off")).toBe("关闭");
    expect(councilLintModeText("future")).toBe("future");
    for (const empty of ["", "  ", undefined, null]) expect(councilLintModeText(empty)).toBe("—");
  });

  it("没通过评审的会，定稿栏不叫「定稿」（那只是最后一版修改稿，叫定稿会让人以为过关了）", () => {
    expect(councilFinalTitle({ status: "done", verdict: "READY" })).toBe("通过评审的定稿");
    const blocked = councilFinalTitle({ status: "done", verdict: "BLOCKED" });
    expect(blocked).toContain("没有通过评审");
    expect(blocked).not.toBe("通过评审的定稿");
    for (const status of ["running", "failed", "cancelled"] as const) {
      expect(councilFinalTitle({ status, verdict: undefined })).toBe("目前最好的方案");
    }
    // 开完却缺结论：按没通过（与基调一致）
    expect(councilFinalTitle({ status: "done", verdict: undefined })).toContain("没有通过评审");
  });
});

describe("评审会：轮次与裁决摘要", () => {
  it("没结束的轮次一律是进行中（哪怕 passed 已经为真）；结束了看是否通过", () => {
    expect(councilRoundResult({ finishedAt: undefined, passed: true })).toBe("running");
    expect(councilRoundResult({ finishedAt: T1, passed: true })).toBe("pass");
    expect(councilRoundResult({ finishedAt: T1, passed: false })).toBe("revise");
    expect(councilRoundResultText("running")).toBe("进行中");
    expect(councilRoundResultText("pass")).toBe("通过");
    expect(councilRoundResultText("revise")).toBe("需要修改");
  });

  it("一位评审的裁决：通过 / 未通过 · N 条必改项 / 没写必改项的未通过", () => {
    expect(councilOpinionText({ passed: true, issues: [] })).toBe("通过");
    expect(councilOpinionText({ passed: false, issues: ["a", "b", "c"] })).toBe("未通过 · 3 条必改项");
    expect(councilOpinionText({ passed: false, issues: [] })).toBe("未通过");
    expect(councilOpinionText({ passed: false, issues: undefined as unknown as string[] })).toBe("未通过");
  });

  it("机检一句话：没问题 / 只有错误 / 只有警告 / 都有", () => {
    const issue = (code: string) => ({ code, message: code });
    expect(councilLintText({ errors: [], warnings: [] })).toBe("机检：无问题");
    expect(councilLintText(undefined)).toBe("机检：无问题");
    expect(councilLintText({ errors: [issue("a"), issue("b")], warnings: [] })).toBe("机检：2 个错误");
    expect(councilLintText({ errors: [], warnings: [issue("w")] })).toBe("机检：1 个警告");
    expect(councilLintText({ errors: [issue("a")], warnings: [issue("w"), issue("x")] })).toBe("机检：1 个错误、2 个警告");
  });
});

describe("评审会：用时", () => {
  const at = (iso: string) => Date.parse(iso);

  it("进行中算到现在；结束的算到结束时间，不随 now 变", () => {
    expect(councilDurationText(run(), at("2026-11-29T10:00:12Z"))).toBe("12 秒");
    const done = run({ status: "done", finishedAt: "2026-11-29T10:03:05Z", updatedAt: "2026-11-29T10:03:06Z" });
    expect(councilDurationText(done, at("2026-11-29T18:00:00Z"))).toBe("3 分 5 秒");
  });

  it("没有结束时间的结束态（失败 / 取消）退回最后更新时间", () => {
    const failed = run({ status: "failed", finishedAt: undefined, updatedAt: "2026-11-29T10:00:40Z" });
    expect(councilDurationText(failed, at("2026-11-29T18:00:00Z"))).toBe("40 秒");
  });

  it("各档的写法", () => {
    const span = (seconds: number) => councilDurationText(
      run({ status: "done", finishedAt: new Date(at(T0) + seconds * 1000).toISOString() }), 0);
    expect(span(0)).toBe("不到 1 秒");
    expect(span(59)).toBe("59 秒");
    expect(span(60)).toBe("1 分");
    expect(span(65)).toBe("1 分 5 秒");
    expect(span(3599)).toBe("59 分 59 秒");
    expect(span(3600)).toBe("1 小时");
    expect(span(3725)).toBe("1 小时 2 分");
  });

  it("时间读不出来或倒挂：返回空串（界面不显示这一项），不出 NaN", () => {
    expect(councilDurationText(run({ startedAt: "坏的" }), at(T1))).toBe("");
    expect(councilDurationText(run({ status: "done", finishedAt: "坏的" }), at(T1))).toBe("");
    expect(councilDurationText(run({ status: "done", finishedAt: "2026-11-29T09:00:00Z" }), at(T1))).toBe("");
    expect(councilDurationText(run({ status: "running" }), at("2026-11-29T09:00:00Z"))).toBe("");
  });
});

describe("评审会：还要不要继续盯", () => {
  const entry = (extra: Record<string, unknown> = {}, state = "ready") => ({ run: run(extra), state });
  const finishedAt = Date.parse(T1);

  it("进行中要盯；开完、取消不盯", () => {
    expect(councilSettled(entry({ status: "running" }), finishedAt)).toBe(false);
    expect(councilSettled(entry({ status: "done", verdict: "READY" }), finishedAt)).toBe(true);
    expect(councilSettled(entry({ status: "cancelled" }), finishedAt)).toBe(true);
  });

  it("盯的时限要盖得住执行器的退避：临时故障后第 1、2 次重试前分别等 10 秒、20 秒（后端 BackoffFor），再留足排队的余量", () => {
    expect(COUNCIL_FAILED_WATCH_MS).toBeGreaterThanOrEqual(60_000);
  });

  it("刚失败的会还要盯一阵：执行器可能在退避后续开同一场会，停太早界面会停在过期的失败上", () => {
    const failed = entry({ status: "failed", finishedAt: T1 });
    expect(councilSettled(failed, finishedAt + 1000)).toBe(false);
    // 边界：恰好等于时限还没过（严格大于才算落定）
    expect(councilSettled(failed, finishedAt + COUNCIL_FAILED_WATCH_MS)).toBe(false);
    expect(councilSettled(failed, finishedAt + COUNCIL_FAILED_WATCH_MS + 1)).toBe(true);
  });

  it("失败却读不出结束时间：不能无限等下去，按落定处理", () => {
    expect(councilSettled(entry({ status: "failed", finishedAt: "坏的", updatedAt: "也坏" }), finishedAt)).toBe(true);
  });

  it("没有这场会的记录（404）不盯；读失败 / 还没读到要继续（网络抖一下不该断掉实时更新）", () => {
    expect(councilSettled({ run: null, state: "missing" }, finishedAt)).toBe(true);
    expect(councilSettled({ run: null, state: "error" }, finishedAt)).toBe(false);
    expect(councilSettled({ run: null, state: "loading" }, finishedAt)).toBe(false);
    expect(councilSettled({ run: null, state: "idle" }, finishedAt)).toBe(false);
  });

  it("读失败但手里有上一次的记录：按那份记录判断（它还在进行中就接着盯）", () => {
    expect(councilSettled({ run: run({ status: "running" }), state: "error" }, finishedAt)).toBe(false);
    expect(councilSettled({ run: run({ status: "done", verdict: "READY" }), state: "error" }, finishedAt)).toBe(true);
  });
});

describe("评审会：读不到记录的提示", () => {
  it("优先用服务端自己的话，没有就兜底", () => {
    expect(councilErrorText(new Error("没有这场评审记录"))).toBe("没有这场评审记录");
    expect(councilErrorText(new Error("  "))).toBe("读取评审记录失败，请稍后再试");
    expect(councilErrorText({})).toBe("读取评审记录失败，请稍后再试");
    expect(councilErrorText(undefined, "换个说法")).toBe("换个说法");
  });
});

describe("评审会：提示词相对定稿的覆盖", () => {
  const final = "无字幕。黑狗四脚着地站在地面，镜头缓慢推近。再次声明：无字幕。";

  it("定稿前后都有追加内容：切成三段，数字只算追加的有字部分", () => {
    const prompt = `竖屏 9:16\n${final}\n画风：电影感`;
    const coverage = councilPromptCoverage(prompt, final);
    expect(coverage).toEqual({
      kind: "partial", before: "竖屏 9:16\n", reviewed: final, after: "\n画风：电影感",
      extraRunes: Array.from("竖屏 9:16").length + Array.from("画风：电影感").length
    });
  });

  it("只有前面追加 / 只有后面追加", () => {
    expect(councilPromptCoverage(`前缀。${final}`, final)).toMatchObject({ kind: "partial", before: "前缀。", after: "", extraRunes: 3 });
    expect(councilPromptCoverage(`${final}后缀！！`, final)).toMatchObject({ kind: "partial", before: "", after: "后缀！！", extraRunes: 4 });
  });

  it("整段就是定稿；前后只有空白不算追加（换行缩进不值得提醒批准的人）", () => {
    expect(councilPromptCoverage(final, final)).toEqual({ kind: "full" });
    expect(councilPromptCoverage(`\n  ${final}\t\n`, final)).toEqual({ kind: "full" });
  });

  it("追加的字数按「字」算，不按 UTF-16 单元（表情符号占两个单元）", () => {
    expect(councilPromptCoverage(`${final}🐕🐕`, final)).toMatchObject({ kind: "partial", extraRunes: 2 });
  });

  it("定稿出现两次时按第一处切，另一份算追加内容（与闸门「整段出现过」的判定一致，宁可多标）", () => {
    expect(councilPromptCoverage(`${final}乙${final}`, final)).toMatchObject({ kind: "partial", before: "", after: `乙${final}` });
  });

  it("没法判断就不标注：没有定稿 / 没有提示词 / 定稿不在提示词里", () => {
    expect(councilPromptCoverage("一段提示词", undefined)).toEqual({ kind: "unknown" });
    expect(councilPromptCoverage("一段提示词", "")).toEqual({ kind: "unknown" });
    expect(councilPromptCoverage("", final)).toEqual({ kind: "unknown" });
    expect(councilPromptCoverage(undefined, final)).toEqual({ kind: "unknown" });
    expect(councilPromptCoverage("完全不相干的一段提示词", final)).toEqual({ kind: "unknown" });
  });

  it("定稿只差一个标点也算不在提示词里（闸门是整段原样匹配，这里不能比它宽松）", () => {
    expect(councilPromptCoverage(`前缀${final.replace("。", "，")}`, final)).toEqual({ kind: "unknown" });
  });

  it("片段：按原顺序拼回去就是提示词原文（高亮不能吞字、改字）；空片段不出", () => {
    const prompt = `竖屏 9:16\n${final}\n画风：电影感`;
    const segments = councilCoverageSegments(councilPromptCoverage(prompt, final));
    expect(segments.map(segment => segment.text).join("")).toBe(prompt);
    expect(segments.map(segment => segment.reviewed)).toEqual([false, true, false]);

    const tail = councilCoverageSegments(councilPromptCoverage(`${final}后缀！！`, final));
    expect(tail).toEqual([{ text: final, reviewed: true }, { text: "后缀！！", reviewed: false }]);
  });

  it("片段：追加内容两头的空白不涂黄，留在不高亮的一边（浏览器验收里黄底多拖出过一个换行）", () => {
    // 定稿 + 换行 + 追加的话：换行跟定稿合成一段，黄底只有追加的话
    expect(councilCoverageSegments(councilPromptCoverage(`${final}\n竖屏特写`, final)))
      .toEqual([{ text: `${final}\n`, reviewed: true }, { text: "竖屏特写", reviewed: false }]);
    // 前后都有追加、两头都带空白：高亮的只是有字的部分，空白与定稿连在一起
    const prompt = `前言  \n${final}\n\n后记 \t`;
    const segments = councilCoverageSegments(councilPromptCoverage(prompt, final));
    expect(segments).toEqual([
      { text: "前言", reviewed: false },
      { text: `  \n${final}\n\n`, reviewed: true },
      { text: "后记", reviewed: false },
      { text: " \t", reviewed: true }
    ]);
    expect(segments.map(segment => segment.text).join("")).toBe(prompt);
    // 追加内容中间的空白不拆（一句话涂成一块）；只有一头有空白也对
    expect(councilCoverageSegments(councilPromptCoverage(`${final}\n第一句 第二句\n第三句`, final)))
      .toEqual([{ text: `${final}\n`, reviewed: true }, { text: "第一句 第二句\n第三句", reviewed: false }]);
    // 一头是纯空白、另一头有字：纯空白不涂黄
    expect(councilCoverageSegments(councilPromptCoverage(`\n${final}后缀`, final)))
      .toEqual([{ text: `\n${final}`, reviewed: true }, { text: "后缀", reviewed: false }]);
  });

  it("不是 partial 就没有片段（整段评审过 / 没法判断都不高亮）", () => {
    expect(councilCoverageSegments({ kind: "full" })).toEqual([]);
    expect(councilCoverageSegments({ kind: "unknown" })).toEqual([]);
  });

  it("说明：追加内容写明字数；整段评审过也说一句；没法判断不说话", () => {
    expect(councilCoverageLegend(councilPromptCoverage(`前缀。${final}`, final))).toContain("黄底的 3 个字");
    expect(councilCoverageLegend(councilPromptCoverage(`前缀。${final}`, final))).toContain("没有经过评审");
    expect(councilCoverageLegend({ kind: "full" })).toContain("评审会评过的那一版");
    expect(councilCoverageLegend({ kind: "unknown" })).toBe("");
  });
});
