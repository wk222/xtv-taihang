import { describe, expect, it } from "vitest";
import { qcChipLabel, qcChipTone, qcDurationText, type QcReport } from "./qc";

describe("qc utils", () => {
  it("无记录时显示出片质检", () => {
    expect(qcChipLabel(undefined)).toBe("出片质检");
    expect(qcChipTone(undefined)).toBe("idle");
  });

  it("多候选时优先展示推荐候选与人工结论", () => {
    const rep: QcReport = {
      generationId: "77",
      recommendedIndex: 1,
      records: [
        {
          id: "1", generationId: "77", outputIndex: 0, mediaId: "11", sheetMediaId: "0",
          probeDurationMs: 5000, probeWidth: 720, probeHeight: 1280, machineOk: true, machineIssues: [],
          visionScore: 6, visionVerdict: "warn", visionSummary: "", visionIssues: [],
          recommended: false, humanDecision: "pending", humanNote: "",
          createdAt: "2026-11-30T00:00:00Z", updatedAt: "2026-11-30T00:00:00Z"
        },
        {
          id: "2", generationId: "77", outputIndex: 1, mediaId: "12", sheetMediaId: "0",
          probeDurationMs: 5100, probeWidth: 720, probeHeight: 1280, machineOk: true, machineIssues: [],
          visionScore: 9, visionVerdict: "pass", visionSummary: "", visionIssues: [],
          recommended: true, humanDecision: "approved", humanNote: "好",
          createdAt: "2026-11-30T00:00:00Z", updatedAt: "2026-11-30T00:00:00Z"
        }
      ]
    };
    expect(qcChipLabel(rep)).toBe("推荐#2 · 9/10 · 已通过");
    expect(qcChipTone(rep)).toBe("approved");
    expect(qcDurationText(5100)).toBe("5.1s");
  });
});
