/**
 * 【太行二开】付费闸门（internal/gate）的前端状态：待批准列表、审批详情缓存、批准 / 驳回。
 *
 * 两条线索：
 *  - 徽标靠轮询 `GET /gate/pending` 知道有几个任务在等批准。新受理的任务没有 WS 事件
 *    （`generation.update` 只推排队之后的状态），所以轮询是唯一来源；页面隐藏时停，回来时立刻补一次；
 *  - 批准 / 驳回改变的是任务状态，画布上的节点要立刻跟上 —— 交给生成 store 的 `refresh` 对一次账，
 *    它会在节点离开「等待批准」时重新接上轮询。
 */
import { gateDuplicateOf, gateErrorText } from "~/utils/gate";
import type { GateOverride, GateRecord, GateSummary } from "~/utils/gate";

type GateDetail = { record: GateRecord; summary: GateSummary };
type GatePending = { items: GateRecord[]; summary: GateSummary };
export type GateApproveRequest = { contentHash: string; overrides?: GateOverride[]; note?: string };

/** 徽标轮询间隔。本机接口、走部分索引，开销很小；页面可见时才轮询。 */
const GATE_POLL_MS = 15_000;

function pageVisible() {
  return typeof document === "undefined" || document.visibilityState !== "hidden";
}

export const useGateStore = defineStore("gate", () => {
  const pending = ref<GateRecord[]>([]);
  const summary = ref<GateSummary | null>(null);
  /** 详情缓存：节点遮罩显示「预计 ¥x」时不必每个节点各请求一次。 */
  const records = ref<Record<string, GateRecord>>({});
  /** 审批对话框当前打开的任务号；空串 = 没开。 */
  const dialogId = ref("");
  /** 批准 / 驳回正在提交（防连点）。 */
  const busy = ref(false);

  // ---- 待批准列表 -------------------------------------------------------

  let inflight: Promise<void> | null = null;
  let again = false;

  /**
   * 刷新待批准列表。单飞：在途时再来一次，只是标记「读完这次再读一遍」——
   * 批准刚落定时发起的刷新，不能让一次更早发出的旧响应盖掉它。
   */
  function refreshPending(): Promise<void> {
    if (inflight) {
      again = true;
      return inflight;
    }
    inflight = (async () => {
      try {
        do {
          again = false;
          const page = await useApi()<GatePending>("/gate/pending");
          pending.value = page.items ?? [];
          summary.value = page.summary ?? null;
          for (const item of pending.value) records.value[item.generationId] = item;
        } while (again);
      } catch {
        // 拉不到不打扰用户：徽标保持上一次的样子，下一轮再试。
      } finally {
        inflight = null;
      }
    })();
    return inflight;
  }

  let watchers = 0;
  let timer: ReturnType<typeof setInterval> | undefined;
  let offVisible: (() => void) | undefined;

  function startPolling() {
    void refreshPending();
    timer = setInterval(() => {
      if (pageVisible()) void refreshPending();
    }, GATE_POLL_MS);
    if (typeof document !== "undefined" && typeof window !== "undefined") {
      const onVisible = () => {
        if (pageVisible()) void refreshPending();
      };
      document.addEventListener("visibilitychange", onVisible);
      window.addEventListener("focus", onVisible);
      offVisible = () => {
        document.removeEventListener("visibilitychange", onVisible);
        window.removeEventListener("focus", onVisible);
      };
    }
  }

  function stopPolling() {
    clearInterval(timer);
    timer = undefined;
    offVisible?.();
    offVisible = undefined;
  }

  /**
   * 开始盯待批准列表；返回「停止」函数。多个组件各盯一次是安全的：引用计数，最后一个退订才真的停。
   */
  function watchPending(): () => void {
    watchers += 1;
    if (watchers === 1) startPolling();
    let released = false;
    return () => {
      if (released) return;
      released = true;
      watchers -= 1;
      if (watchers === 0) stopPolling();
    };
  }

  // ---- 详情与决定 -------------------------------------------------------

  /** 取一条审批详情（总是读最新的，对话框打开时用）。 */
  async function loadRecord(generationId: string): Promise<GateRecord> {
    const detail = await useApi()<GateDetail>(`/generations/${generationId}/gate`);
    records.value[generationId] = detail.record;
    summary.value = detail.summary;
    return detail.record;
  }

  /** 取缓存里的详情，没有就读一次；读不到返回 undefined（遮罩上只是不显示金额）。 */
  async function ensureRecord(generationId: string): Promise<GateRecord | undefined> {
    const cached = records.value[generationId];
    if (cached) return cached;
    try {
      return await loadRecord(generationId);
    } catch {
      return undefined;
    }
  }

  function open(generationId: string) {
    dialogId.value = generationId;
  }

  function close() {
    dialogId.value = "";
  }

  /** 决定落定之后：列表重读、画布上的节点对账。两件互不依赖，一件失败不影响另一件。 */
  async function afterDecision(generationId: string) {
    pending.value = pending.value.filter(item => item.generationId !== generationId);
    await Promise.allSettled([refreshPending(), useGenerationStore().refresh(generationId)]);
  }

  /**
   * 批准并提交。⚠️ 请求里的 `contentHash` 必须是详情里给人看的那一份的哈希：
   * 批准的是「看到的内容」，内容在这期间被改过服务端会拒（40902）。
   * 失败时错误原样抛出，由调用方用 `gateErrorText` 翻成人话。
   */
  async function approve(generationId: string, request: GateApproveRequest): Promise<GateRecord> {
    busy.value = true;
    try {
      const detail = await useApi()<GateDetail>(`/generations/${generationId}/approve`, {
        method: "POST",
        body: request
      });
      records.value[generationId] = detail.record;
      summary.value = detail.summary;
      await afterDecision(generationId);
      return detail.record;
    } finally {
      busy.value = false;
    }
  }

  /** 驳回：先记决定再取消任务并退款。 */
  async function reject(generationId: string, note?: string): Promise<GateRecord> {
    busy.value = true;
    try {
      const detail = await useApi()<GateDetail>(`/generations/${generationId}/reject`, {
        method: "POST",
        body: note ? { note } : {}
      });
      records.value[generationId] = detail.record;
      summary.value = detail.summary;
      await afterDecision(generationId);
      return detail.record;
    } finally {
      busy.value = false;
    }
  }

  /**
   * 受理被「同内容进行中」拦下（40990）时的处置；返回 true 表示这个错误已经处理完，调用方不必再报错。
   * 已有任务正在等批准 → 直接打开它的审批对话框；在生成中 → 只提示。
   */
  function onAcceptError(cause: unknown, notify: (message: string) => void): boolean {
    const duplicate = gateDuplicateOf(cause);
    if (!duplicate) return false;
    notify(gateErrorText(cause));
    if (duplicate.id && duplicate.state === "awaiting_approval") open(duplicate.id);
    void refreshPending();
    return true;
  }

  return {
    pending, summary, records, dialogId, busy,
    refreshPending, watchPending, loadRecord, ensureRecord, open, close, approve, reject, onAcceptError
  };
});
