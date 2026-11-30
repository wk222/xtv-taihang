import { defineStore } from "pinia";
import type { QcDecisionResult, QcReport } from "~/utils/qc";

interface QcEntry {
  loading: boolean;
  inspecting: boolean;
  deciding: boolean;
  error: string;
  report?: QcReport;
  retryHint: string;
}

function emptyEntry(): QcEntry {
  return { loading: false, inspecting: false, deciding: false, error: "", retryHint: "" };
}

export const useQcStore = defineStore("taihang-qc", () => {
  const api = useApi();
  const entries = ref<Record<string, QcEntry>>({});
  const openGenerationId = ref("");

  function entryOf(generationId: string): QcEntry {
    return entries.value[generationId] ?? emptyEntry();
  }

  function setEntry(generationId: string, patch: Partial<QcEntry>) {
    entries.value = {
      ...entries.value,
      [generationId]: { ...entryOf(generationId), ...patch }
    };
  }

  async function refresh(generationId: string) {
    if (!generationId) return;
    setEntry(generationId, { loading: true, error: "" });
    try {
      const report = await api<QcReport>(`/generations/${generationId}/qc`);
      setEntry(generationId, { loading: false, report });
    } catch (cause) {
      setEntry(generationId, {
        loading: false,
        error: cause instanceof Error ? cause.message : "读取质检结果失败"
      });
    }
  }

  async function inspect(generationId: string, visionModel = "") {
    if (!generationId) return;
    setEntry(generationId, { inspecting: true, error: "" });
    try {
      const report = await api<QcReport>(`/generations/${generationId}/qc/inspect`, {
        method: "POST",
        body: { visionModel }
      });
      setEntry(generationId, { inspecting: false, report });
    } catch (cause) {
      setEntry(generationId, {
        inspecting: false,
        error: cause instanceof Error ? cause.message : "执行质检失败"
      });
    }
  }

  async function decide(generationId: string, action: "approve" | "reject", outputIndex: number, note: string) {
    if (!generationId) return;
    setEntry(generationId, { deciding: true, error: "" });
    try {
      const res = await api<QcDecisionResult>(
        `/generations/${generationId}/qc/${action}`,
        { method: "POST", body: { outputIndex, note } }
      );
      const cur = entryOf(generationId).report;
      if (cur) {
        const nextRecords = cur.records.map(r => r.outputIndex === res.record.outputIndex ? res.record : r);
        setEntry(generationId, {
          deciding: false,
          report: { ...cur, records: nextRecords },
          retryHint: res.retryPromptHint ?? ""
        });
      } else {
        setEntry(generationId, { deciding: false, retryHint: res.retryPromptHint ?? "" });
      }
    } catch (cause) {
      setEntry(generationId, {
        deciding: false,
        error: cause instanceof Error ? cause.message : "提交人工审片失败"
      });
    }
  }

  function open(generationId: string) {
    openGenerationId.value = generationId;
    void refresh(generationId);
  }

  function close() {
    openGenerationId.value = "";
  }

  return { entries, openGenerationId, entryOf, refresh, inspect, decide, open, close };
});
