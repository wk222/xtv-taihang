/**
 * 【太行二开】设置 → 付费闸门与评审会：页面用到的纯函数（金额换算、模型策略行、只提交改过的键）。
 *
 * 金额的两个口径别混：全局日预算在设置里按「元」存（`gate.daily_budget_yuan`），
 * 模型单价在策略里按「分 / 计价单位」存（`fenPerUnit`）；界面一律显示元，进出口各换算一次。
 */

import { COUNCIL_MODEL_CODE } from "./councilModel";

export type PolicyMode = "default" | "yes" | "no";

export interface ModelLite {
  code: string;
  name: string;
  domain: string;
  status: string;
}

export interface GatePolicyDto {
  modelCode: string;
  approve: boolean | null;
  fenPerUnit: number;
  requireCouncil: boolean;
}

export interface PolicyRow {
  code: string;
  name: string;
  domain: string;
  enabled: boolean;
  mode: PolicyMode;
  /** 元 / 计价单位（视频按秒、图片按张、文本按千字，随模型报价） */
  yuan: number;
  requireCouncil: boolean;
  /** 库里已有这条策略（没有 = 全部默认） */
  saved: boolean;
}

// 评审会自己的占位模型（COUNCIL_MODEL_CODE，来自 councilModel.ts）不参与策略与发言人选择。
// ⚠️ 不要在本文件再导出同名常量：Nuxt 自动导入遇到重名会改用本文件的，画布首屏包就会拖进整个 gateSettings。

export const POLICY_MODE_LABELS: Record<PolicyMode, string> = {
  default: "按默认",
  yes: "一定要批准",
  no: "免批准"
};

const MAX_FEN = 100_000_000;
const DOMAIN_ORDER = ["video", "image", "audio", "text"];
export const DOMAIN_LABELS: Record<string, string> = { video: "视频", image: "图片", audio: "音频", text: "文本" };

export function modeOf(approve: boolean | null | undefined): PolicyMode {
  return approve === true ? "yes" : approve === false ? "no" : "default";
}

export function approveOf(mode: PolicyMode): boolean | null {
  return mode === "yes" ? true : mode === "no" ? false : null;
}

/** 元 → 分：四舍五入，夹在后端接受的范围内；空 / 非数字 / 负数都当 0。 */
export function yuanToFen(yuan: number | null | undefined): number {
  const v = Number(yuan);
  if (!Number.isFinite(v) || v <= 0) return 0;
  return Math.min(MAX_FEN, Math.round(v * 100));
}

export function fenToYuan(fen: number | null | undefined): number {
  const v = Number(fen);
  return Number.isFinite(v) && v > 0 ? v / 100 : 0;
}

/** 「按默认」时这个模型实际会怎样（视频默认要批准，其余默认免）。 */
export function defaultBehaviorText(domain: string): string {
  return domain === "video" ? "默认：要批准" : "默认：免批准";
}

/** 这一行最终会不会要批准（界面上给一个一眼能看的结论）。 */
export function needsApproval(row: Pick<PolicyRow, "mode" | "domain">): boolean {
  if (row.mode === "yes") return true;
  if (row.mode === "no") return false;
  return row.domain === "video";
}

/**
 * 模型 + 已有策略 → 表格行：视频在前、停用的在后；策略指向的模型已不在目录里时仍保留一行（别让它悄悄失效）。
 */
export function buildPolicyRows(models: ModelLite[], policies: GatePolicyDto[]): PolicyRow[] {
  const byCode = new Map(policies.map(p => [p.modelCode, p]));
  const rows: PolicyRow[] = [];
  const seen = new Set<string>();
  for (const m of models) {
    if (m.code === COUNCIL_MODEL_CODE || seen.has(m.code)) continue;
    seen.add(m.code);
    const p = byCode.get(m.code);
    rows.push({
      code: m.code, name: m.name || m.code, domain: m.domain, enabled: m.status === "enabled",
      mode: modeOf(p?.approve), yuan: fenToYuan(p?.fenPerUnit), requireCouncil: p?.requireCouncil ?? false, saved: !!p
    });
  }
  for (const p of policies) {
    if (seen.has(p.modelCode)) continue;
    rows.push({
      code: p.modelCode, name: p.modelCode, domain: "", enabled: false,
      mode: modeOf(p.approve), yuan: fenToYuan(p.fenPerUnit), requireCouncil: p.requireCouncil, saved: true
    });
  }
  const rank = (r: PolicyRow) => (r.enabled ? 0 : 100) + (DOMAIN_ORDER.indexOf(r.domain) === -1 ? 9 : DOMAIN_ORDER.indexOf(r.domain));
  return rows.map((r, i) => ({ r, i })).sort((a, b) => rank(a.r) - rank(b.r) || a.i - b.i).map(x => x.r);
}

export function policyBody(row: PolicyRow): Omit<GatePolicyDto, "modelCode"> {
  return { approve: approveOf(row.mode), fenPerUnit: yuanToFen(row.yuan), requireCouncil: row.requireCouncil };
}

/** 一行是否和已保存的不同（保存按钮只在有改动时可点）。 */
export function policyDirty(row: PolicyRow, saved: GatePolicyDto | undefined): boolean {
  if (!saved) return row.mode !== "default" || row.yuan > 0 || row.requireCouncil;
  const b = policyBody(row);
  return b.approve !== saved.approve || b.fenPerUnit !== saved.fenPerUnit || b.requireCouncil !== saved.requireCouncil;
}

export interface SettingItemLite {
  key: string;
  value: unknown;
}

/**
 * 只提交改过的键。密钥类（AgentGo 令牌）读回来只是掩码：**绝不把掩码写回去**，
 * 只有用户键入了新值（或点了「清除」）才提交。
 */
export function changedSettings(
  items: SettingItemLite[],
  form: Record<string, unknown>,
  keys: readonly string[],
  secrets: { key: string; typed: string; clear: boolean }[] = []
): Record<string, unknown> {
  const secretKeys = new Set(secrets.map(s => s.key));
  const out: Record<string, unknown> = {};
  for (const it of items) {
    if (!keys.includes(it.key) || secretKeys.has(it.key)) continue;
    if (form[it.key] !== it.value) out[it.key] = form[it.key];
  }
  for (const s of secrets) {
    if (s.clear) out[s.key] = "";
    else if (s.typed.trim()) out[s.key] = s.typed.trim();
  }
  return out;
}

/** 密钥类设置的状态词：只说有没有设、尾号是什么（读回的值本身就是掩码）。 */
export function secretStatus(masked: unknown): string {
  const s = typeof masked === "string" ? masked.trim() : "";
  return s ? `已设置（${s}）` : "未设置";
}

/** 内置评审角色（与后端 `council/domain.AllCritics` 一致；目前只有这两个清单）。 */
export const ALL_CRITICS = ["编剧", "导演"] as const;

/** 设置值 → 勾选的角色：按内置顺序、过滤不认识的名字（后端同样处理）；一个都没有时后端回退为全选，界面同样显示全选。 */
export function criticsFromSetting(raw: unknown): string[] {
  const text = typeof raw === "string" ? raw : "";
  const picked = ALL_CRITICS.filter(c => text.includes(c));
  return picked.length ? [...picked] : [...ALL_CRITICS];
}

/** 勾选的角色 → 设置值（按内置顺序，逗号分隔）。 */
export function criticsToSetting(list: readonly string[]): string {
  return ALL_CRITICS.filter(c => list.includes(c)).join(",");
}
