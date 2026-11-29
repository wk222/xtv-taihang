/**
 * 【太行二开】评审会（internal/council）的前端状态：评审记录缓存、进行中的盯梢、评审抽屉的开关。
 *
 * 一场会有两个「门牌」：
 *  - 按**任务号**读（`GET /generations/{id}/council`）：节点角标、节点上的失败原因、从节点打开抽屉；
 *  - 按**记录号**读（`GET /council/runs/{id}`）：审批卡上闸门记着的是「哪一场会评审过这段提示词」，
 *    它不是评审会任务的号。
 * 两种读法各有各的缓存条目，互不覆盖（审批卡里的会都已经开完，节点上的才需要实时）。
 *
 * 评审会的进行没有 WS 事件，所以「盯」靠轮询：谁需要实时数据谁 `watchRun`，引用计数，
 * 最后一个退订才停；页面隐藏时不读。
 */
import { ErrorCode } from "@tabtv/api-client";
import { errorCode } from "~/utils/asyncState";
import { councilErrorText } from "~/utils/council";
import type { CouncilRun } from "~/utils/council";

/** 要看哪一场会：按任务号，或按记录号。 */
export type CouncilTarget = { generationId: string } | { runId: string };

export type CouncilEntryState = "idle" | "loading" | "ready" | "missing" | "error";

/**
 * 一个缓存条目。
 *  - `ready`：读到了记录（`error` 非空表示最近一次刷新失败，但手里还有上一次的记录）；
 *  - `missing`：服务端说没有这场会（404）—— 不是出错，是这个任务没开过会；
 *  - `error`：读失败且手里没有记录。
 */
export type CouncilEntry = { run: CouncilRun | null; state: CouncilEntryState; error: string };

/** 盯梢的轮询间隔。本机接口、读一行记录，开销很小；页面可见时才轮询。 */
export const COUNCIL_POLL_MS = 1_500;

const IDLE: CouncilEntry = Object.freeze({ run: null, state: "idle", error: "" }) as CouncilEntry;

function pageVisible() {
  return typeof document === "undefined" || document.visibilityState !== "hidden";
}

function keyOf(target: CouncilTarget): string {
  return "runId" in target ? `r:${target.runId}` : `g:${target.generationId}`;
}

function pathOf(target: CouncilTarget): string {
  return "runId" in target ? `/council/runs/${target.runId}` : `/generations/${target.generationId}/council`;
}

type Follower = { stopWhen?: (entry: CouncilEntry) => boolean };
type Group = { target: CouncilTarget; followers: Set<Follower>; timer: ReturnType<typeof setInterval> | undefined };

export const useCouncilStore = defineStore("council", () => {
  const entries = ref<Record<string, CouncilEntry>>({});
  /** 评审抽屉当前看的那一场会；没开 = null。 */
  const openTarget = ref<CouncilTarget | null>(null);

  function entryOf(target: CouncilTarget): CouncilEntry {
    return entries.value[keyOf(target)] ?? IDLE;
  }

  // ---- 读取 -------------------------------------------------------------

  async function load(target: CouncilTarget, key: string): Promise<void> {
    // 已经有记录时刷新不回到 loading：界面不能每次轮询都闪一下骨架屏。
    if (!entries.value[key]?.run) entries.value[key] = { run: null, state: "loading", error: "" };
    try {
      const run = await useApi()<CouncilRun>(pathOf(target));
      entries.value[key] = { run, state: "ready", error: "" };
    } catch (cause) {
      if (errorCode(cause) === ErrorCode.NOT_FOUND) {
        entries.value[key] = { run: null, state: "missing", error: "" };
        return;
      }
      const error = councilErrorText(cause);
      const kept = entries.value[key]?.run ?? null;
      entries.value[key] = kept ? { run: kept, state: "ready", error } : { run: null, state: "error", error };
    }
  }

  const inflight = new Map<string, Promise<void>>();
  const again = new Set<string>();

  /**
   * 读一次最新的。单飞：在途时再来一次，只是标记「读完这次再读一遍」——
   * 不并发，也不会让一次更早发出的旧响应盖掉更晚的。永不抛（失败写进条目）。
   */
  function refresh(target: CouncilTarget): Promise<void> {
    const key = keyOf(target);
    const running = inflight.get(key);
    if (running) {
      again.add(key);
      return running;
    }
    const task = (async () => {
      try {
        do {
          again.delete(key);
          await load(target, key);
        } while (again.has(key));
      } finally {
        inflight.delete(key);
      }
    })();
    inflight.set(key, task);
    return task;
  }

  /** 有记录就用缓存（不请求）；没有（含「没有这场会」）就读一次 —— 那场会也许是刚建起来的。 */
  function ensure(target: CouncilTarget): Promise<void> {
    return entryOf(target).run ? Promise.resolve() : refresh(target);
  }

  // ---- 盯梢 -------------------------------------------------------------

  const groups = new Map<string, Group>();

  function leave(key: string, follower: Follower) {
    const group = groups.get(key);
    if (!group || !group.followers.delete(follower)) return;
    if (group.followers.size === 0) {
      clearInterval(group.timer);
      groups.delete(key);
    }
  }

  async function tick(key: string): Promise<void> {
    const group = groups.get(key);
    if (!group) return;
    await refresh(group.target);
    const live = groups.get(key); // 等读取的这会儿，可能已经都退订了
    if (!live) return;
    const entry = entryOf(live.target);
    for (const follower of [...live.followers]) {
      if (follower.stopWhen?.(entry)) leave(key, follower);
    }
  }

  /**
   * 盯一场会：立刻读一次，之后按间隔读；返回「退订」函数（可重复调用）。
   * 多个组件盯同一场会共用一个定时器；`stopWhen` 让调用方在「已经落定」时自动退订自己（不影响别人）。
   */
  function watchRun(target: CouncilTarget, stopWhen?: (entry: CouncilEntry) => boolean): () => void {
    const key = keyOf(target);
    let group = groups.get(key);
    if (!group) {
      group = { target, followers: new Set(), timer: undefined };
      groups.set(key, group);
    }
    const mine: Follower = { stopWhen };
    group.followers.add(mine);
    if (group.timer === undefined) {
      group.timer = setInterval(() => {
        if (pageVisible()) void tick(key);
      }, COUNCIL_POLL_MS);
    }
    void tick(key); // 新来的人马上要有数据（也让已经落定的条目立刻把他退订掉）
    return () => leave(key, mine);
  }

  // ---- 抽屉 -------------------------------------------------------------

  function open(target: CouncilTarget) {
    openTarget.value = target;
  }

  function close() {
    openTarget.value = null;
  }

  return { entries, openTarget, entryOf, refresh, ensure, watchRun, open, close };
});
