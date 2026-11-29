import { computed, reactive, ref } from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 生成 store 对闸门 store 是**动态引入**（闸门代码不进画布首屏包）：这里替换模块本身，而不是全局函数。
const gateStore = vi.hoisted(() => ({ refreshPending: vi.fn(async () => undefined) }));
vi.mock("~/stores/gate", () => ({ useGateStore: () => gateStore }));

/**
 * 付费闸门对生成 store 的钉子（太行二开 M2）。
 *
 * 「等待批准」是一个**不会自己变的状态**：没有排队、没有死线、也没有推送事件。生成 store 的轮询、对账、恢复
 * 三条路径原先都假设「非终态 = 迟早会变」，对这个状态各有一种坏法，而且都不报错：
 *   - 照旧每秒轮询 → 开一晚上是几万次请求，三分钟后还会把节点改成「仍在处理中」；
 *   - 被批准之后没人再轮询 → 节点永远停在「等待批准」，任务其实已经在跑；
 *   - 刷新页面后不认这个状态 → 节点不再跟踪，批准了也不更新。
 */
type GenerationStore = {
  generate: (nodeId: string, request: Record<string, unknown>) => Promise<string>;
  refresh: (generationId: string) => Promise<void>;
  restore: () => Promise<void>;
  open: (projectId: string) => void;
};

type NodeState = { id: string; data: { nodeType: string; generation?: Record<string, unknown> } };

function setup(initialNodes: NodeState[]) {
  const nodes = initialNodes;
  const statusOf: Record<string, string> = {};
  const canvas = {
    nodes,
    // 与真实 canvas store 一样把补丁写进节点：生成 store 靠节点上的旧状态判断「刚离开等待批准」。
    updateGeneration: vi.fn((nodeId: string, patch: Record<string, unknown>) => {
      const node = nodes.find(item => item.id === nodeId);
      if (node) node.data.generation = { ...node.data.generation, ...patch };
    }),
    scheduleSave: vi.fn(),
    onGenerationLinked: () => () => undefined
  };
  const realtime = {
    state: "idle",
    on: () => () => undefined,
    onReconnected: () => () => undefined,
    onDisconnected: () => () => undefined,
    subscribe: () => () => undefined,
    isSubscribed: () => false,
    connect: vi.fn(),
    disconnect: vi.fn(),
    activeTopics: () => [] as string[]
  };
  const api = vi.fn(async (url: string, options?: { method?: string }) => {
    if (url === "/generations" && options?.method === "POST") return { id: "g1", status: "awaiting_approval" };
    const output = /^\/generations\/([^/]+)\/outputs$/.exec(url);
    if (output) return [];
    const detail = /^\/generations\/([^/]+)$/.exec(url);
    if (detail) return { id: detail[1], status: statusOf[detail[1]] ?? "running", progress: 0 };
    throw new Error(`未预期的请求 ${url}`);
  });
  const instances = new Map<string, unknown>();
  vi.stubGlobal("ref", ref);
  vi.stubGlobal("computed", computed);
  vi.stubGlobal("defineStore", (id: string, setupFn: () => Record<string, unknown>) => () => {
    if (!instances.has(id)) instances.set(id, reactive(setupFn()));
    return instances.get(id);
  });
  vi.stubGlobal("useRuntimeConfig", () => ({ public: { apiBase: "/api/v1" } }));
  vi.stubGlobal("useAuthStore", () => ({ accessToken: "A1", withTokenRefresh: (send: (token: string) => Promise<unknown>) => send("A1") }));
  vi.stubGlobal("useCanvasStore", () => canvas);
  vi.stubGlobal("useWorkspaceStore", () => reactive({ currentId: "" }));
  vi.stubGlobal("useRealtimeStore", () => realtime);
  vi.stubGlobal("useApi", () => api);
  return { api, canvas, statusOf };
}

async function load() {
  const { useGenerationStore } = await import("./generation");
  return useGenerationStore() as unknown as GenerationStore;
}

const detailCalls = (api: ReturnType<typeof setup>["api"], id: string) =>
  api.mock.calls.filter(([url]) => url === `/generations/${id}`).length;

const node = (generation?: Record<string, unknown>): NodeState => ({ id: "n1", data: { nodeType: "video", generation } });
const request = { projectId: "p1", nodeId: "n1", operation: "t2v", modelCode: "m" };

beforeEach(() => {
  vi.resetModules();
  vi.useFakeTimers();
  gateStore.refreshPending.mockClear();
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("生成 store：等待批准", () => {
  it("受理后任务在等批准：问一次就停，不再每秒轮询，也不会改成「仍在处理中」", async () => {
    const { api, statusOf, canvas } = setup([node()]);
    statusOf.g1 = "awaiting_approval";
    const generation = await load();
    await generation.generate("n1", request);
    await vi.advanceTimersByTimeAsync(0);
    expect(detailCalls(api, "g1")).toBe(1);

    // 过了很久（远超 180 次轮询的总时长）：仍然只有那一次
    await vi.advanceTimersByTimeAsync(10 * 60_000);
    expect(detailCalls(api, "g1")).toBe(1);

    const last = canvas.nodes[0].data.generation;
    expect(last?.status).toBe("awaiting_approval");
    expect(JSON.stringify(canvas.updateGeneration.mock.calls)).not.toContain("仍在处理中");
    // 徽标要立刻知道有新的待批准任务（新受理的任务没有推送事件）；闸门 store 是动态引入的，等它落地
    await vi.waitFor(() => expect(gateStore.refreshPending).toHaveBeenCalled());
  });

  it("批准之后 refresh：立刻对一次账，并重新接上轮询直到终态", async () => {
    const { api, statusOf, canvas } = setup([node()]);
    statusOf.g1 = "awaiting_approval";
    const generation = await load();
    await generation.generate("n1", request);
    await vi.advanceTimersByTimeAsync(0);
    expect(detailCalls(api, "g1")).toBe(1);

    statusOf.g1 = "queued"; // 用户在对话框里批准了
    await generation.refresh("g1");
    await vi.advanceTimersByTimeAsync(0);
    expect(canvas.nodes[0].data.generation?.status).toBe("queued");
    const afterRefresh = detailCalls(api, "g1");
    expect(afterRefresh).toBeGreaterThanOrEqual(2);

    // 轮询重新跑起来了：每秒一次，直到终态
    await vi.advanceTimersByTimeAsync(3000);
    expect(detailCalls(api, "g1")).toBeGreaterThan(afterRefresh);
    statusOf.g1 = "success";
    await vi.advanceTimersByTimeAsync(1000);
    expect(canvas.nodes[0].data.generation?.status).toBe("success");
    const done = detailCalls(api, "g1");
    await vi.advanceTimersByTimeAsync(10_000);
    expect(detailCalls(api, "g1")).toBe(done); // 终态之后不再轮询
  });

  it("批准后 refresh 与已有的轮询不叠加：同一个任务始终只有一条轮询", async () => {
    // 画布刚打开：节点上还是「等待批准」，但这期间已经在别处被批准了 → 首次轮询读到 queued，
    // 此时 applyResponse 会想「重新接上轮询」，而这条轮询本来就在跑，不能再起第二条。
    const { api, statusOf } = setup([node({ id: "g1", status: "awaiting_approval" })]);
    statusOf.g1 = "queued";
    const generation = await load();
    generation.open("p1");
    await generation.restore();
    await vi.advanceTimersByTimeAsync(3000);
    // 1 次首查 + 每秒 1 次 × 3 秒 = 4；两条轮询的话是 7 左右
    expect(detailCalls(api, "g1")).toBe(4);
  });

  it("驳回之后 refresh：节点落成已取消，并停止跟踪", async () => {
    const { api, statusOf, canvas } = setup([node()]);
    statusOf.g1 = "awaiting_approval";
    const generation = await load();
    await generation.generate("n1", request);
    await vi.advanceTimersByTimeAsync(0);

    statusOf.g1 = "cancelled";
    await generation.refresh("g1");
    expect(canvas.nodes[0].data.generation).toMatchObject({ status: "failed", errorCode: "cancelled" });

    const count = detailCalls(api, "g1");
    await generation.refresh("g1"); // 已落定、不再跟踪：什么也不做
    expect(detailCalls(api, "g1")).toBe(count);
  });

  it("刷新页面（restore）：节点上的「等待批准」被重新接上跟踪，之后 refresh 才有效", async () => {
    const { api, statusOf } = setup([node({ id: "g1", status: "awaiting_approval" })]);
    statusOf.g1 = "awaiting_approval";
    const generation = await load();
    generation.open("p1");
    await generation.restore();
    await vi.advanceTimersByTimeAsync(0);
    expect(detailCalls(api, "g1")).toBe(1);

    statusOf.g1 = "running";
    await generation.refresh("g1");
    expect(detailCalls(api, "g1")).toBeGreaterThanOrEqual(2);
  });

  it("没在跟踪的任务 refresh 什么也不做（它不在本页的画布上）", async () => {
    const { api } = setup([node()]);
    const generation = await load();
    await generation.refresh("g404");
    expect(api).not.toHaveBeenCalled();
  });

  it("对账失败不抛：节点保持原样", async () => {
    const { api, statusOf, canvas } = setup([node()]);
    statusOf.g1 = "awaiting_approval";
    const generation = await load();
    await generation.generate("n1", request);
    await vi.advanceTimersByTimeAsync(0);
    api.mockRejectedValueOnce(new Error("网络断了"));
    await expect(generation.refresh("g1")).resolves.toBeUndefined();
    expect(canvas.nodes[0].data.generation?.status).toBe("awaiting_approval");
  });
});
