/**
 * 【太行二开】付费闸门的前端纯函数：状态词、金额、批准条件、错误文案。
 *
 * 抽成纯函数是为了能单测：这几处判错的方向都不会报错——
 *  - 把「没设单价」显示成 ¥0.00，用户会以为这次是免费的；
 *  - 放行项没勾齐就让「批准」可点，服务端会 422，但用户已经不信这个按钮了；
 *  - 把「内容变了」的 409 当成普通失败，用户会反复点同一个批准。
 *
 * 命名带 `gate` 前缀：Nuxt 会把 utils/ 里的导出全部自动导入成全局，不加前缀容易与别处撞名。
 */
import { ErrorCode } from "@tabtv/api-client";
import type { components } from "@tabtv/api-client";
import { errorCode } from "~/utils/asyncState";

export type GateRecord = components["schemas"]["GateRecord"];
export type GateSummary = components["schemas"]["GateSummary"];
export type GateOverride = components["schemas"]["GateOverride"];
export type GateInput = components["schemas"]["GateInput"];
export type GateSpec = components["schemas"]["GateSpec"];

/** 生成任务的「等待批准」状态词（与后端 generation.status 一致）。 */
export const GATE_AWAITING = "awaiting_approval";

/**
 * 是不是「等待批准」。
 *
 * ⚠️ 它**不是终态**（`isTerminalStatus` 不认它）：任务还活着，只是在等人。
 *    也**不是进行中**（`queued` / `running`）：没有排队、没有死线，不该转圈、不该轮询。
 */
export function gateIsAwaiting(status: string | undefined | null): boolean {
  return status === GATE_AWAITING;
}

/**
 * 金额（分）→ 文案。
 *
 * ⚠️ 0 分 = 没给这个模型设单价（或免费通道）。写成「¥0.00」会让人以为这次一定免费，
 *    而事实是「系统不知道要花多少」，所以单独写「未设单价」。
 */
export function gateFormatFen(fen: number | null | undefined): string {
  const value = Number(fen);
  if (!Number.isFinite(value) || value <= 0) return "未设单价";
  return `¥${(value / 100).toFixed(2)}`;
}

/**
 * 已经批准 / 已经花掉的金额（分）→ 文案。
 *
 * 与 `gateFormatFen` 相反：这里的 0 就是 0（今天还没批准过任何一笔），写「¥0.00」才对；
 * 把它写成「未设单价」是浏览器实测时才发现的错 —— 预算那一栏变成「已批准 未设单价 / 不限」，读不通。
 */
export function gateFormatSpend(fen: number | null | undefined): string {
  const value = Number(fen);
  return `¥${((Number.isFinite(value) && value > 0 ? value : 0) / 100).toFixed(2)}`;
}

/** 今日预算（分）→ 文案：0 = 不限。 */
export function gateFormatBudget(fen: number | null | undefined): string {
  const value = Number(fen);
  if (!Number.isFinite(value) || value <= 0) return "不限";
  return `¥${(value / 100).toFixed(2)}`;
}

// 计价单位的量词（算式里「5 秒 × ¥0.06 / 秒」用）与各类型的「条数」量词。
const PRICE_UNIT_WORD: Record<string, string> = { per_second: "秒", per_image: "张", per_time: "次", per_kchar: "千字" };
const COUNT_WORD: Record<string, string> = { video: "条", image: "张", audio: "条", text: "条" };

/** 有没有规格：旧记录（M2b 之前受理的）条数为 0，没有规格。 */
function hasSpec(spec: GateSpec | undefined | null): spec is GateSpec {
  return spec != null && Number(spec.count) > 0;
}

/**
 * 审批卡上的规格一行：「5 秒 · 1 条 · 9:16 · 720p · 无音频」。
 *
 * ⚠️ 没有规格（旧记录）返回空串，界面据此整行不显示 —— 不能拿默认值充数，否则卡上写的就不是受理时的事实。
 *    画幅 / 清晰度 / 音频只写**参数里确实有**的：没写就不写，不替上游编一个默认值。
 */
export function gateSpecText(spec: GateSpec | undefined | null, resultType?: string): string {
  if (!hasSpec(spec)) return "";
  const parts: string[] = [];
  if (spec.durationSec > 0) parts.push(`${spec.durationSec} 秒`);
  parts.push(`${spec.count} ${COUNT_WORD[resultType ?? ""] ?? "个"}`);
  if (spec.aspectRatio) parts.push(spec.aspectRatio);
  if (spec.resolution) parts.push(spec.resolution);
  if (spec.audio === true) parts.push("含音频");
  else if (spec.audio === false) parts.push("无音频");
  return parts.join(" · ");
}

/**
 * 计价算式：「5 秒 × ¥0.06 / 秒 = ¥0.30」，让人看懂总价怎么来的。
 *
 * 只在算式**确实成立**时才给，否则返回空串（界面不写这一行）：
 *  - 没有规格 / 没有计价单位 / 没设单价 —— 没有可写的算式（没设单价另有「未设单价」提示）；
 *  - 数量 × 单价 ≠ 总价（估价被封顶）—— 一个与总价对不上的算式，比没有算式更糟。
 */
export function gateSpecFormula(spec: GateSpec | undefined | null, estFen: number | null | undefined): string {
  if (!hasSpec(spec)) return "";
  const word = PRICE_UNIT_WORD[spec.priceUnit];
  if (!word || !(spec.fenPerUnit > 0) || !(spec.units > 0)) return "";
  if (spec.units * spec.fenPerUnit !== Number(estFen)) return "";
  return `${spec.units} ${word} × ${gateFormatFen(spec.fenPerUnit)} / ${word} = ${gateFormatFen(estFen)}`;
}

const OVERRIDE_SHORT: Record<string, string> = { lint: "机检", council: "评审会" };
const OVERRIDE_LABEL: Record<string, string> = {
  lint: "机检发现了错误，我已看过，仍要提交",
  council: "没有通过评审会，我已看过，仍要提交"
};

/** 放行项的短名（报错里用）。词表外的原样返回。 */
export function gateOverrideShort(item: string): string {
  return OVERRIDE_SHORT[item] ?? item;
}

/** 放行项在复选框旁边的完整说明。词表外的原样返回。 */
export function gateOverrideLabel(item: string): string {
  return OVERRIDE_LABEL[item] ?? item;
}

/** 还缺哪些放行项（必需的减去已勾选的）。 */
export function gateMissingOverrides(
  record: Pick<GateRecord, "requiredOverrides">,
  picked: readonly string[]
): string[] {
  return (record.requiredOverrides ?? []).filter(item => !picked.includes(item));
}

const DECISION_TEXT: Record<string, string> = { approved: "已批准", rejected: "已驳回", expired: "已过期" };

/** 决定 → 文案；词表外原样显示。 */
export function gateDecisionText(decision: string | undefined | null): string {
  if (!decision) return "";
  return DECISION_TEXT[decision] ?? decision;
}

/**
 * 「批准」按钮为什么不能点；空串 = 可以点。
 *
 * 只挡**一定会被服务端拒绝**的情况，让用户在点之前就知道缺什么；
 * 预算与内容哈希这类要服务端才能判的，留给服务端，错误再翻成人话（`gateErrorText`）。
 */
export function gateBlockedReason(
  record: Pick<GateRecord, "decision" | "generationStatus" | "requiredOverrides"> | undefined,
  picked: readonly string[]
): string {
  if (!record) return "正在加载";
  if (record.decision) return `这个任务${gateDecisionText(record.decision)}，不能再批准`;
  if (!gateIsAwaiting(record.generationStatus)) return "这个任务已经不在等待批准了";
  const missing = gateMissingOverrides(record, picked);
  if (missing.length > 0) return `请先勾选：${missing.map(gateOverrideShort).join("、")}`;
  return "";
}

/** 距离自动取消还有多久。`now` 注入是为了测试。 */
export function gateRemainingText(expiresAt: string | undefined | null, now: number = Date.now()): string {
  const target = Date.parse(String(expiresAt ?? ""));
  if (!Number.isFinite(target)) return "";
  const ms = target - now;
  if (ms <= 0) return "已到期，即将自动取消";
  const minutes = Math.floor(ms / 60000);
  if (minutes < 1) return "不到 1 分钟后自动取消";
  if (minutes < 60) return `${minutes} 分钟后自动取消`;
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return rest ? `${hours} 小时 ${rest} 分后自动取消` : `${hours} 小时后自动取消`;
}

/** 从 `useApi` 抛出的错误里取 `details`；取不到返回空对象。 */
export function gateErrorDetails(cause: unknown): Record<string, unknown> {
  if (!cause || typeof cause !== "object" || !("data" in cause)) return {};
  const details = (cause as { data?: { details?: unknown } }).data?.details;
  return details && typeof details === "object" && !Array.isArray(details) ? details as Record<string, unknown> : {};
}

function messageOf(cause: unknown): string {
  if (cause && typeof cause === "object" && "message" in cause) {
    const message = (cause as { message?: unknown }).message;
    if (typeof message === "string" && message.trim()) return message;
  }
  return "";
}

/**
 * 批准 / 驳回 / 受理失败 → 给人看的话。
 *
 * 已知的码给针对性的说明（告诉用户下一步该做什么）；其余用服务端自己的 message；都没有就兜底。
 */
export function gateErrorText(cause: unknown, fallback = "操作失败，请稍后再试"): string {
  const details = gateErrorDetails(cause);
  switch (errorCode(cause)) {
    case ErrorCode.VERSION_CONFLICT:
      return "你看到的内容已经变了（比如提示词被改过），请重新打开再批准。";
    case ErrorCode.INVALID_STATE_TRANSITION:
      return "这个任务已经被处理过了（批准、驳回、到期或取消）。";
    case ErrorCode.GATE_OVERRIDE_REQUIRED: {
      const missing = Array.isArray(details.missing) ? details.missing.map(item => gateOverrideShort(String(item))) : [];
      return missing.length > 0 ? `还缺放行确认：${missing.join("、")}。` : "还缺放行确认。";
    }
    case ErrorCode.QUOTA_EXCEEDED:
      return details.reason === "gate_over_budget"
        ? "超出今日预算，今天不能再批准了。"
        : messageOf(cause) || fallback;
    case ErrorCode.GATE_DUPLICATE_LIVE:
      return "同样内容的任务已经在等待批准或生成中，不会重复提交。";
    default:
      return messageOf(cause) || fallback;
  }
}

/**
 * 受理时被「同内容进行中」拦下（40990）：取出已有任务的号与状态，界面据此引导去批准那一个。
 * 不是这个错误返回 undefined。
 */
export function gateDuplicateOf(cause: unknown): { id: string; state: string } | undefined {
  if (errorCode(cause) !== ErrorCode.GATE_DUPLICATE_LIVE) return undefined;
  const details = gateErrorDetails(cause);
  return {
    id: typeof details.existingId === "string" ? details.existingId : "",
    state: typeof details.existingState === "string" ? details.existingState : ""
  };
}

/** 一个模型 + 操作 + 结果类型的一行摘要，列表里用。 */
export function gateRecordTitle(record: Pick<GateRecord, "modelCode" | "operationCode" | "resultType">): string {
  const kind = ({ video: "视频", image: "图片", audio: "音频", text: "文本" } as Record<string, string>)[record.resultType]
    ?? record.resultType;
  return `${kind} · ${record.modelCode}`;
}

/** 提示词的单行预览：折叠空白、截断。 */
export function gatePromptPreview(prompt: string | undefined | null, max = 48): string {
  const text = String(prompt ?? "").replace(/\s+/g, " ").trim();
  return text.length > max ? `${text.slice(0, max)}…` : text;
}
