/**
 * 【太行二开】评审会（internal/council）的前端纯函数：状态词、轮次摘要、定稿覆盖切分。
 *
 * 抽成纯函数是为了能单测。这几处判错的方向都不会报错，只会让人看错：
 *  - 把「没有通过评审」说成「已完成」，用户会以为定稿过关了；
 *  - 把提示词里评审之后追加的内容当成评审过的，批准的人会放心地花钱；
 *  - 失败原因只给「生成失败」，用户不知道该改设置还是该重试。
 *
 * 命名带 `council` 前缀：Nuxt 会把 utils/ 里的导出全部自动导入成全局，不加前缀容易与别处撞名。
 */
import type { components } from "@tabtv/api-client";

export type CouncilRun = components["schemas"]["CouncilRun"];
export type CouncilRound = components["schemas"]["CouncilRound"];
export type CouncilOpinion = components["schemas"]["CouncilOpinion"];
export type CouncilLint = components["schemas"]["GateLint"];

/** 发言模型填这个保留名 = 让 AgentGo 的会话发言（与后端 `AgentGoModel` 一致）。 */
export const COUNCIL_AGENTGO_MODEL = "agentgo";

/** 一场会失败之后，还要继续盯多久（毫秒）：执行器可能在退避之后把同一场会续开，立刻停盯会让界面停在过期的「失败」上。 */
export const COUNCIL_FAILED_WATCH_MS = 120_000;

export type CouncilTone = "running" | "pass" | "block" | "fail" | "cancel";

/**
 * 这场会现在的「基调」，界面据此上色、选词。
 *
 * ⚠️ 开完（done）但结论不是 READY 的一律按「未通过」：缺结论是不该发生的事，
 *    出现时宁可显示成没过，也不能显示成通过。
 */
export function councilTone(run: Pick<CouncilRun, "status" | "verdict">): CouncilTone {
  switch (run.status) {
    case "running": return "running";
    case "cancelled": return "cancel";
    case "failed": return "fail";
    default: return run.verdict === "READY" ? "pass" : "block";
  }
}

/** 已经开完的轮数（进行中的那一轮不算）。 */
export function councilFinishedRounds(run: Pick<CouncilRun, "rounds">): number {
  return (run.rounds ?? []).filter(round => Boolean(round.finishedAt)).length;
}

/**
 * 进行中的会正在开第几轮：最后一轮还没结束就是它；否则是下一轮，但不超过轮数上限
 * （最后一轮通过之后到收尾之间的一小会儿，不能显示成「第 4 轮 / 共 3 轮」）。
 */
export function councilCurrentRound(run: Pick<CouncilRun, "rounds" | "config">): number {
  const rounds = run.rounds ?? [];
  const last = rounds[rounds.length - 1];
  if (last && !last.finishedAt) return last.index;
  const next = rounds.length + 1;
  const max = Number(run.config?.rounds);
  return Number.isFinite(max) && max >= 1 && next > max ? max : next;
}

/** 节点角标 / 抽屉标题上的一句话状态。 */
export function councilStatusText(run: Pick<CouncilRun, "status" | "verdict" | "rounds" | "config" | "note">): string {
  switch (councilTone(run)) {
    case "running": return `评审中 · 第 ${councilCurrentRound(run)} 轮`;
    case "pass": return `评审通过 · ${(run.rounds ?? []).length} 轮`;
    case "block": return `未通过评审 · ${(run.rounds ?? []).length} 轮`;
    case "cancel": return "评审已取消";
    default: {
      const done = councilFinishedRounds(run);
      return run.note === "not_started" || done === 0 ? "评审会没开成" : `评审中断 · 开了 ${done} 轮`;
    }
  }
}

/** 结论词（审批卡与抽屉里用）；词表外返回空串。 */
export function councilVerdictText(verdict: string | undefined | null): string {
  if (verdict === "READY") return "通过";
  if (verdict === "BLOCKED") return "未通过";
  return "";
}

const NOTE_TEXT: Record<string, string> = {
  rounds_exhausted: "轮数用完了，仍有必改项没改掉",
  no_change: "修改员没有改动方案，再评也是同样的结论，已提前结束",
  not_started: "准备阶段就被拒了，一轮评审都没有开过"
};

/** 结束原因 → 人话；没有原因返回空串，词表外原样返回。 */
export function councilNoteText(note: string | undefined | null): string {
  if (!note) return "";
  return NOTE_TEXT[note] ?? note;
}

const LINT_MODE_TEXT: Record<string, string> = {
  enforce: "严格：命中规则按错误处理，本轮不通过",
  warn: "宽松：命中规则只提示，不拦",
  off: "关闭"
};

/** 机检严重度 → 人话；词表外原样给，空的写破折号。 */
export function councilLintModeText(mode: string | undefined | null): string {
  const value = String(mode ?? "").trim();
  if (!value) return "—";
  return LINT_MODE_TEXT[value] ?? value;
}

/**
 * 定稿那一栏的标题。⚠️ 没通过评审的会，定稿栏不能叫「定稿」：
 * 那只是最后一版修改稿，叫「定稿」会让人以为它过关了。
 */
export function councilFinalTitle(run: Pick<CouncilRun, "status" | "verdict">): string {
  switch (councilTone(run)) {
    case "pass": return "通过评审的定稿";
    case "block": return "最后一版方案（没有通过评审）";
    default: return "目前最好的方案";
  }
}

/** 发言人的名字：AgentGo 的会话单独叫出来，其余就是文本模型的编码。 */
export function councilSpeakerText(model: string | undefined | null): string {
  const value = String(model ?? "").trim();
  if (!value) return "—";
  return value.toLowerCase() === COUNCIL_AGENTGO_MODEL ? "AgentGo 会话" : value;
}

export type CouncilRoundResult = "running" | "pass" | "revise";

/** 一轮的结果：没结束 = 进行中；结束了看是否全票通过。 */
export function councilRoundResult(round: Pick<CouncilRound, "finishedAt" | "passed">): CouncilRoundResult {
  if (!round.finishedAt) return "running";
  return round.passed ? "pass" : "revise";
}

const ROUND_RESULT_TEXT: Record<CouncilRoundResult, string> = { running: "进行中", pass: "通过", revise: "需要修改" };

export function councilRoundResultText(result: CouncilRoundResult): string {
  return ROUND_RESULT_TEXT[result];
}

/** 一位评审的裁决一句话：通过；或「未通过 · 3 条必改项」。 */
export function councilOpinionText(opinion: Pick<CouncilOpinion, "passed" | "issues">): string {
  if (opinion.passed) return "通过";
  const count = (opinion.issues ?? []).length;
  return count > 0 ? `未通过 · ${count} 条必改项` : "未通过";
}

/** 机检结果一句话：「机检：无问题」「机检：2 个错误、1 个警告」。 */
export function councilLintText(lint: Partial<CouncilLint> | undefined | null): string {
  const errors = lint?.errors?.length ?? 0;
  const warnings = lint?.warnings?.length ?? 0;
  if (errors === 0 && warnings === 0) return "机检：无问题";
  const parts: string[] = [];
  if (errors > 0) parts.push(`${errors} 个错误`);
  if (warnings > 0) parts.push(`${warnings} 个警告`);
  return `机检：${parts.join("、")}`;
}

/** 毫秒数 → 「12 秒」「3 分 5 秒」「1 小时 2 分」。 */
function formatSeconds(totalSeconds: number): string {
  if (totalSeconds < 1) return "不到 1 秒";
  if (totalSeconds < 60) return `${totalSeconds} 秒`;
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  if (minutes < 60) return seconds ? `${minutes} 分 ${seconds} 秒` : `${minutes} 分`;
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return rest ? `${hours} 小时 ${rest} 分` : `${hours} 小时`;
}

/**
 * 这场会用了多久。进行中算到 `now`；结束的算到结束时间（没有结束时间退回最后更新时间）。
 * 时间读不出来或倒挂返回空串，界面据此不显示这一项。`now` 注入是为了测试。
 */
export function councilDurationText(
  run: Pick<CouncilRun, "status" | "startedAt" | "finishedAt" | "updatedAt">,
  now: number = Date.now()
): string {
  const start = Date.parse(String(run.startedAt ?? ""));
  if (!Number.isFinite(start)) return "";
  const end = run.status === "running" ? now : Date.parse(String(run.finishedAt ?? run.updatedAt ?? ""));
  if (!Number.isFinite(end) || end < start) return "";
  return formatSeconds(Math.round((end - start) / 1000));
}

/**
 * 这场会还要不要继续盯（抽屉轮询用）。
 *  - 进行中：要；
 *  - 开完 / 取消：不要；
 *  - 没开成（失败）：刚失败的一阵子还要盯 —— 执行器遇到临时故障会在退避之后把同一场会续开，
 *    停得太早界面就停在过期的「失败」上；过了 `COUNCIL_FAILED_WATCH_MS` 才认为真的落定；
 *  - 没有这场会的记录（404）：不要，没有什么可盯的。
 *  - 读失败、还没读到：要（网络抖一下不该让实时更新断掉）。
 */
export function councilSettled(
  entry: { run: CouncilRun | null; state: string },
  now: number = Date.now()
): boolean {
  if (entry.state === "missing") return true;
  const run = entry.run;
  if (!run) return false;
  switch (run.status) {
    case "done":
    case "cancelled":
      return true;
    case "failed": {
      const finished = Date.parse(String(run.finishedAt ?? run.updatedAt ?? ""));
      return !Number.isFinite(finished) || now - finished > COUNCIL_FAILED_WATCH_MS;
    }
    default:
      return false;
  }
}

/** 「读不到评审记录」时给人看的话：优先用服务端自己的 message。 */
export function councilErrorText(cause: unknown, fallback = "读取评审记录失败，请稍后再试"): string {
  if (cause && typeof cause === "object" && "message" in cause) {
    const message = (cause as { message?: unknown }).message;
    if (typeof message === "string" && message.trim()) return message;
  }
  return fallback;
}

/** 提示词相对评审定稿的覆盖情况。 */
export type CouncilCoverage =
  /** 没法判断（没有定稿 / 提示词，或定稿没出现在提示词里）：界面不做任何标注，不替人下结论。 */
  | { kind: "unknown" }
  /** 整段提示词就是评审过的那一版（前后只有空白）。 */
  | { kind: "full" }
  /** 评审过的定稿前后还有别的内容：这些内容没有经过评审。 */
  | { kind: "partial"; before: string; reviewed: string; after: string; extraRunes: number };

function runeCount(text: string): number {
  return Array.from(text).length;
}

/**
 * 把要发给上游的提示词按评审定稿切开：定稿之前、定稿本身、定稿之后。
 *
 * 闸门认「评审过」就是看定稿是不是**整段原样**出现在提示词里（后端 `strpos`），这里用同样的规则（`indexOf`）找，
 * 所以闸门说评审过的，这里一定找得到。找不到（比如拿错了记录）返回 `unknown`，不做任何标注。
 * 前后只有空白不算「追加内容」：换行、缩进不值得提醒批准的人。
 */
export function councilPromptCoverage(
  prompt: string | undefined | null,
  finalText: string | undefined | null
): CouncilCoverage {
  const text = String(prompt ?? "");
  const reviewed = String(finalText ?? "");
  if (!text || !reviewed) return { kind: "unknown" };
  const at = text.indexOf(reviewed);
  if (at < 0) return { kind: "unknown" };
  const before = text.slice(0, at);
  const after = text.slice(at + reviewed.length);
  if (!before.trim() && !after.trim()) return { kind: "full" };
  return { kind: "partial", before, reviewed, after, extraRunes: runeCount(before.trim()) + runeCount(after.trim()) };
}

/**
 * 切分之后按顺序渲染的片段；`reviewed` 为假的是要黄底高亮的追加内容。空片段不出，相邻的同类合成一段。
 *
 * 追加内容两头的空白（评审定稿与追加的话之间的换行、缩进）不涂黄：黄底只涂有字的部分，空白算在不高亮的一边 ——
 * 否则那个换行会把黄底从上一行的行尾拖下来，图例里说「N 个字」而画面上黄的不止 N 个字。
 */
export function councilCoverageSegments(coverage: CouncilCoverage): { text: string; reviewed: boolean }[] {
  if (coverage.kind !== "partial") return [];
  const segments: { text: string; reviewed: boolean }[] = [];
  const push = (text: string, reviewed: boolean) => {
    if (text === "") return;
    const last = segments[segments.length - 1];
    if (last?.reviewed === reviewed) last.text += text;
    else segments.push({ text, reviewed });
  };
  const extra = (text: string) => {
    if (!text.trim()) {
      push(text, true); // 只有空白：没有字可高亮
      return;
    }
    const head = text.length - text.trimStart().length;
    const tail = text.length - text.trimEnd().length;
    push(text.slice(0, head), true);
    push(text.slice(head, text.length - tail), false);
    push(text.slice(text.length - tail), true);
  };
  extra(coverage.before);
  push(coverage.reviewed, true);
  extra(coverage.after);
  return segments;
}

/** 覆盖情况的一句话说明（审批卡上提示词下面）；没有可说的返回空串。 */
export function councilCoverageLegend(coverage: CouncilCoverage): string {
  if (coverage.kind === "full") return "整段提示词就是评审会评过的那一版。";
  if (coverage.kind === "partial") {
    return `黄底的 ${coverage.extraRunes} 个字是评审会定稿之外的内容（评审之后追加的），没有经过评审。`;
  }
  return "";
}
