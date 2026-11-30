/**
 * 【太行二开】出片后质检与人审（缺口 A，S6 / S7）纯函数。
 */

import type { components } from "@xtv/api-client";

export type QcMachineIssue = components["schemas"]["QcMachineIssue"];
export type QcRecord = components["schemas"]["QcRecord"];
export type QcReport = components["schemas"]["QcReport"];
export type QcInspectRequest = components["schemas"]["QcInspectRequest"];
export type QcDecisionRequest = components["schemas"]["QcDecisionRequest"];
export type QcDecisionResult = components["schemas"]["QcDecisionResult"];

export type QcTone = "idle" | "pass" | "warn" | "fail" | "approved" | "rejected";

export function qcPrimaryRecord(report: QcReport | undefined): QcRecord | undefined {
  if (!report?.records?.length) return undefined;
  return report.records.find(r => r.recommended) ?? report.records[0];
}

export function qcChipLabel(report: QcReport | undefined): string {
  const rec = qcPrimaryRecord(report);
  if (!rec) return "出片质检";
  const prefix = (report?.records.length ?? 0) > 1 ? `推荐#${rec.outputIndex + 1} · ` : "";
  const score = rec.visionScore > 0 ? `${rec.visionScore}/10` : (rec.machineOk ? "机检通过" : "机检异常");
  if (rec.humanDecision === "approved") return `${prefix}${score} · 已通过`;
  if (rec.humanDecision === "rejected") return `${prefix}${score} · 已退回`;
  return `${prefix}${score}`;
}

export function qcChipTone(report: QcReport | undefined): QcTone {
  const rec = qcPrimaryRecord(report);
  if (!rec) return "idle";
  if (rec.humanDecision === "approved") return "approved";
  if (rec.humanDecision === "rejected") return "rejected";
  if (!rec.machineOk || rec.visionVerdict === "fail") return "fail";
  if (rec.visionVerdict === "warn") return "warn";
  if (rec.visionVerdict === "pass") return "pass";
  return "idle";
}

export function qcDurationText(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return "未知";
  return `${(ms / 1000).toFixed(1)}s`;
}
