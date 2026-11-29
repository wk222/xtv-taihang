import { reactive, ref } from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ErrorCode } from "@tabtv/api-client";

/**
 * 付费闸门 store 的钉子（太行二开 M2）：待批准列表的刷新与轮询、批准 / 驳回的落定、同内容进行中的处置。
 * Nuxt 自动导入的全局函数（defineStore / useApi / useGenerationStore）一律注入替身。
 */
type Json = Record<string, unknown>;

function record(id: string, extra: Json = {}): Json {
  return {
    generationId: id, projectId: "p1", nodeId: "n1", generationStatus: "awaiting_approval", contentHash: `h-${id}`,
    modelCode: "kling", operationCode: "t2v", resultType: "video", estFen: 150, effectivePrompt: "一只狗", inputs: [],
    lint: { errors: [], warnings: [] }, requireCouncil: false, requiredOverrides: [],
    requestedAt: "2026-11-29T10:00:00Z", expiresAt: "2026-11-30T10:00:00Z", ...extra
  };
}

const summaryOf = (pendingCount: number): Json => ({
  pendingCount, pendingFen: pendingCount * 150, todayApprovedCount: 0, todayApprovedFen: 0, dailyBudgetFen: 0
});

function apiError(code: number, details?: unknown) {
  return Object.assign(new Error("服务端文案"), { data: { code, details } });
}

type GateStore = {
  pending: Json[];
  summary: Json | null;
  records: Record<string, Json>;
  dialogId: string;
  busy: boolean;
  refreshPending: () => Promise<void>;
  watchPending: () => () => void;
  loadRecord: (id: string) => Promise<Json>;
  ensureRecord: (id: string) => Promise<Json | undefined>;
  open: (id: string) => void;
  close: () => void;
  approve: (id: string, request: Json) => Promise<Json>;
  reject: (id: string, note?: string) => Promise<Json>;
  onAcceptError: (cause: unknown, notify: (message: string) => void) => boolean;
};

function setup() {
  const generation = { refresh: vi.fn(async () => undefined) };
  const api = vi.fn(async (url: string, _options?: Json): Promise<unknown> => {
    if (url === "/gate/pending") return { items: [], summary: summaryOf(0) };
    throw new Error(`未预期的请求 ${url}`);
  });
  const instances = new Map<string, unknown>();
  vi.stubGlobal("ref", ref);
  vi.stubGlobal("defineStore", (id: string, setupFn: () => Json) => () => {
    if (!instances.has(id)) instances.set(id, reactive(setupFn()));
    return instances.get(id);
  });
  vi.stubGlobal("useApi", () => api);
  vi.stubGlobal("useGenerationStore", () => generation);
  return { api, generation };
}

async function load() {
  const { useGateStore } = await import("./gate");
  return useGateStore() as unknown as GateStore;
}

const callsTo = (api: ReturnType<typeof setup>["api"], url: string) => api.mock.calls.filter(([u]) => u === url).length;
const flush = () => vi.advanceTimersByTimeAsync(0);

beforeEach(() => {
  vi.resetModules();
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("闸门 store：待批准列表", () => {
  it("读取列表与汇总，并把详情放进缓存（节点遮罩显示金额时不必逐个请求）", async () => {
    const { api } = setup();
    api.mockResolvedValueOnce({ items: [record("1"), record("2")], summary: summaryOf(2) });
    const gate = await load();
    await gate.refreshPending();
    expect(gate.pending.map(item => item.generationId)).toEqual(["1", "2"]);
    expect(gate.summary).toMatchObject({ pendingCount: 2, pendingFen: 300 });
    expect(gate.records["2"]).toMatchObject({ estFen: 150 });
  });

  it("读取失败不打扰用户：列表保持上一次的样子，也不抛", async () => {
    const { api } = setup();
    api.mockResolvedValueOnce({ items: [record("1")], summary: summaryOf(1) });
    const gate = await load();
    await gate.refreshPending();
    api.mockRejectedValueOnce(new Error("网络断了"));
    await expect(gate.refreshPending()).resolves.toBeUndefined();
    expect(gate.pending).toHaveLength(1);
  });

  it("在途时再请求只是「读完再读一遍」：不并发，且最终以更晚发出的那次为准", async () => {
    const { api } = setup();
    let release!: (value: unknown) => void;
    api.mockImplementationOnce(() => new Promise(resolve => { release = resolve; }));
    api.mockResolvedValueOnce({ items: [record("1"), record("2")], summary: summaryOf(2) });
    const gate = await load();

    const first = gate.refreshPending();
    const second = gate.refreshPending();
    expect(callsTo(api, "/gate/pending")).toBe(1); // 没有并发的第二个请求
    release({ items: [record("1")], summary: summaryOf(1) }); // 更早发出的旧响应
    await Promise.all([first, second]);

    expect(callsTo(api, "/gate/pending")).toBe(2);
    expect(gate.pending.map(item => item.generationId)).toEqual(["1", "2"]); // 旧响应没有盖掉新的
  });
});

describe("闸门 store：徽标轮询", () => {
  it("watchPending 立刻读一次，之后按间隔读；引用计数，最后一个退订才真的停", async () => {
    const { api } = setup();
    const gate = await load();
    const stopA = gate.watchPending();
    const stopB = gate.watchPending();
    await flush();
    expect(callsTo(api, "/gate/pending")).toBe(1); // 两个组件各盯一次，不会各读一次

    await vi.advanceTimersByTimeAsync(15_000);
    expect(callsTo(api, "/gate/pending")).toBe(2);

    stopA();
    await vi.advanceTimersByTimeAsync(15_000);
    expect(callsTo(api, "/gate/pending")).toBe(3); // 还有一个在盯
    stopA(); // 重复退订无效，不能把别人的那份也扣掉
    await vi.advanceTimersByTimeAsync(15_000);
    expect(callsTo(api, "/gate/pending")).toBe(4);

    stopB();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(callsTo(api, "/gate/pending")).toBe(4); // 全部退订：不再轮询
  });

  it("页面隐藏时不轮询；回到前台立刻补一次", async () => {
    const { api } = setup();
    const doc = { visibilityState: "hidden", addEventListener: vi.fn(), removeEventListener: vi.fn() };
    const win = { addEventListener: vi.fn(), removeEventListener: vi.fn() };
    vi.stubGlobal("document", doc);
    vi.stubGlobal("window", win);
    const gate = await load();
    const stop = gate.watchPending();
    await flush();
    const afterStart = callsTo(api, "/gate/pending");

    await vi.advanceTimersByTimeAsync(60_000);
    expect(callsTo(api, "/gate/pending")).toBe(afterStart); // 隐藏中：一次都不读

    doc.visibilityState = "visible";
    const onVisible = doc.addEventListener.mock.calls.find(([name]) => name === "visibilitychange")?.[1] as () => void;
    onVisible();
    await flush();
    expect(callsTo(api, "/gate/pending")).toBe(afterStart + 1);

    stop();
    expect(doc.removeEventListener).toHaveBeenCalledWith("visibilitychange", onVisible);
  });
});

describe("闸门 store：详情", () => {
  it("loadRecord 总是读最新的并更新缓存；ensureRecord 优先用缓存", async () => {
    const { api } = setup();
    api.mockResolvedValue({ record: record("7", { estFen: 999 }), summary: summaryOf(1) });
    const gate = await load();
    gate.records["7"] = record("7", { estFen: 1 });

    expect(await gate.ensureRecord("7")).toMatchObject({ estFen: 1 });
    expect(callsTo(api, "/generations/7/gate")).toBe(0);

    await gate.loadRecord("7");
    expect(gate.records["7"]).toMatchObject({ estFen: 999 });
  });

  it("ensureRecord 读不到返回 undefined（遮罩只是不显示金额），不抛", async () => {
    const { api } = setup();
    api.mockRejectedValue(new Error("404"));
    const gate = await load();
    await expect(gate.ensureRecord("8")).resolves.toBeUndefined();
  });
});

describe("闸门 store：批准与驳回", () => {
  it("批准：带上看到的内容哈希 / 放行项 / 备注；落定后列表与画布节点都跟上", async () => {
    const { api, generation } = setup();
    const decided = record("1", { decision: "approved", generationStatus: "queued" });
    api.mockImplementation(async (url: string) => {
      if (url === "/generations/1/approve") return { record: decided, summary: summaryOf(0) };
      return { items: [], summary: summaryOf(0) };
    });
    const gate = await load();
    gate.pending = [record("1"), record("2")];

    const result = await gate.approve("1", { contentHash: "h-1", overrides: ["lint"], note: "看过了" });

    const call = api.mock.calls.find(([url]) => url === "/generations/1/approve");
    expect(call?.[1]).toEqual({ method: "POST", body: { contentHash: "h-1", overrides: ["lint"], note: "看过了" } });
    expect(result).toBe(decided);
    expect(gate.records["1"]).toMatchObject({ decision: "approved", generationStatus: "queued" }); // 缓存换成最新的
    expect(gate.pending.map(item => item.generationId)).not.toContain("1"); // 乐观移除
    expect(callsTo(api, "/gate/pending")).toBe(1); // 之后重读列表
    expect(generation.refresh).toHaveBeenCalledWith("1"); // 画布节点对账
    expect(gate.busy).toBe(false);
  });

  it("批准落定后，即使重读列表失败，已处理的任务也不再留在待批准列表里（徽标不能还亮着）", async () => {
    const { api } = setup();
    api.mockImplementation(async (url: string) => {
      if (url === "/generations/1/approve") return { record: record("1", { decision: "approved" }), summary: summaryOf(1) };
      throw new Error("列表接口挂了");
    });
    const gate = await load();
    gate.pending = [record("1"), record("2")];
    await gate.approve("1", { contentHash: "h-1" });
    expect(gate.pending.map(item => item.generationId)).toEqual(["2"]);
  });

  it("批准失败：错误原样抛出（界面翻成人话），不对账，busy 复位，列表不被乐观移除", async () => {
    const { api, generation } = setup();
    api.mockRejectedValue(apiError(ErrorCode.VERSION_CONFLICT));
    const gate = await load();
    gate.pending = [record("1")];

    await expect(gate.approve("1", { contentHash: "h-old" })).rejects.toMatchObject({ data: { code: ErrorCode.VERSION_CONFLICT } });
    expect(generation.refresh).not.toHaveBeenCalled();
    expect(gate.pending).toHaveLength(1);
    expect(gate.busy).toBe(false);
  });

  it("驳回：有备注带备注，没有就发空对象；落定后同样跟上", async () => {
    const { api, generation } = setup();
    const decided = record("1", { decision: "rejected", generationStatus: "cancelled" });
    api.mockImplementation(async (url: string) => {
      if (url === "/generations/1/reject") return { record: decided, summary: summaryOf(0) };
      return { items: [], summary: summaryOf(0) };
    });
    const gate = await load();

    await gate.reject("1");
    await gate.reject("1", "提示词写错了");

    const bodies = api.mock.calls.filter(([url]) => url === "/generations/1/reject").map(([, options]) => (options as Json).body);
    expect(bodies).toEqual([{}, { note: "提示词写错了" }]);
    expect(generation.refresh).toHaveBeenCalledTimes(2);
  });

  it("画布节点对账失败不拖累批准的结果（两件事互不依赖）", async () => {
    const { api, generation } = setup();
    api.mockImplementation(async (url: string) => {
      if (url === "/generations/1/approve") return { record: record("1", { decision: "approved" }), summary: summaryOf(0) };
      return { items: [], summary: summaryOf(0) };
    });
    generation.refresh.mockRejectedValueOnce(new Error("对账炸了"));
    const gate = await load();
    await expect(gate.approve("1", { contentHash: "h-1" })).resolves.toMatchObject({ decision: "approved" });
  });
});

describe("闸门 store：对话框与受理时的重复", () => {
  it("open / close 控制审批对话框", async () => {
    setup();
    const gate = await load();
    gate.open("5");
    expect(gate.dialogId).toBe("5");
    gate.close();
    expect(gate.dialogId).toBe("");
  });

  it("同内容已在等批准（40990）：提示，并直接打开那个任务的审批对话框", async () => {
    const { api } = setup();
    const gate = await load();
    const notify = vi.fn();
    const handled = gate.onAcceptError(
      apiError(ErrorCode.GATE_DUPLICATE_LIVE, { existingId: "42", existingState: "awaiting_approval" }),
      notify
    );
    expect(handled).toBe(true);
    expect(notify).toHaveBeenCalledTimes(1);
    expect(gate.dialogId).toBe("42");
    await flush();
    expect(callsTo(api, "/gate/pending")).toBe(1); // 顺带刷新列表
  });

  it("同内容已在生成中：只提示，没有可批准的东西，不打开对话框", async () => {
    setup();
    const gate = await load();
    const notify = vi.fn();
    expect(gate.onAcceptError(apiError(ErrorCode.GATE_DUPLICATE_LIVE, { existingId: "42", existingState: "running" }), notify)).toBe(true);
    expect(notify).toHaveBeenCalledTimes(1);
    expect(gate.dialogId).toBe("");
  });

  it("别的错误不处理：返回 false、不提示、不开对话框，交还调用方照常报错", async () => {
    setup();
    const gate = await load();
    const notify = vi.fn();
    expect(gate.onAcceptError(apiError(ErrorCode.QUOTA_EXCEEDED), notify)).toBe(false);
    expect(gate.onAcceptError(new Error("x"), notify)).toBe(false);
    expect(notify).not.toHaveBeenCalled();
    expect(gate.dialogId).toBe("");
  });
});
