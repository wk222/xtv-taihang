import { reactive, ref } from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ErrorCode } from "@tabtv/api-client";

/**
 * 评审会 store 的钉子（太行二开 M4）：按任务号 / 记录号读取、404 与出错的区分、单飞、盯梢（引用计数、
 * 页面隐藏不读、落定自动退订）、抽屉开关。Nuxt 自动导入的全局函数（defineStore / useApi）一律注入替身。
 */
type Json = Record<string, unknown>;

function run(id: string, extra: Json = {}): Json {
  return {
    id, generationId: `g${id}`, status: "running", version: 1,
    config: { model: "council_chat", rounds: 3, critics: ["编剧", "导演"], maxParallel: 2, lintMode: "enforce" },
    input: "方案", rounds: [], finalText: "方案", lint: { errors: [], warnings: [] },
    startedAt: "2026-11-29T10:00:00Z", updatedAt: "2026-11-29T10:00:00Z", ...extra
  };
}

function apiError(code: number, message = "服务端文案") {
  return Object.assign(new Error(message), { data: { code } });
}

type Entry = { run: Json | null; state: string; error: string };
type Target = { generationId: string } | { runId: string };
type CouncilStore = {
  entries: Record<string, Entry>;
  openTarget: Target | null;
  entryOf: (target: Target) => Entry;
  refresh: (target: Target) => Promise<void>;
  ensure: (target: Target) => Promise<void>;
  watchRun: (target: Target, stopWhen?: (entry: Entry) => boolean) => () => void;
  open: (target: Target) => void;
  close: () => void;
};

function setup() {
  const api = vi.fn(async (url: string, _options?: Json): Promise<unknown> => {
    throw new Error(`未预期的请求 ${url}`);
  });
  const instances = new Map<string, unknown>();
  vi.stubGlobal("ref", ref);
  vi.stubGlobal("defineStore", (id: string, setupFn: () => Json) => () => {
    if (!instances.has(id)) instances.set(id, reactive(setupFn()));
    return instances.get(id);
  });
  vi.stubGlobal("useApi", () => api);
  return { api };
}

async function load() {
  const { useCouncilStore } = await import("./council");
  return useCouncilStore() as unknown as CouncilStore;
}

const callsTo = (api: ReturnType<typeof setup>["api"], url: string) => api.mock.calls.filter(([u]) => u === url).length;
const flush = () => vi.advanceTimersByTimeAsync(0);
const G7 = { generationId: "7" };
const PATH_G7 = "/generations/7/council";

beforeEach(() => {
  vi.resetModules();
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("评审会 store：读取", () => {
  it("按任务号读：走任务的评审接口，条目就绪；没读过的目标是空闲占位", async () => {
    const { api } = setup();
    api.mockResolvedValueOnce(run("9"));
    const council = await load();
    expect(council.entryOf(G7)).toMatchObject({ run: null, state: "idle", error: "" });

    await council.refresh(G7);
    expect(api).toHaveBeenCalledWith(PATH_G7);
    expect(council.entryOf(G7)).toMatchObject({ state: "ready", error: "", run: { id: "9" } });
  });

  it("按记录号读：走记录接口；与按任务号读各有各的条目，互不覆盖（记录号与任务号数值相同也一样：两个是不同的序列）", async () => {
    const { api } = setup();
    api.mockImplementation(async (url: string) => (url === "/council/runs/7" ? run("7", { finalText: "按记录号" }) : run("9", { finalText: "按任务号" })));
    const council = await load();
    await council.refresh({ runId: "7" });
    await council.refresh(G7);
    expect(callsTo(api, "/council/runs/7")).toBe(1);
    expect(callsTo(api, PATH_G7)).toBe(1);
    expect(council.entryOf({ runId: "7" }).run).toMatchObject({ finalText: "按记录号" });
    expect(council.entryOf(G7).run).toMatchObject({ finalText: "按任务号" });
  });

  it("404 是「这个任务没有评审记录」，不是出错：条目是 missing、没有错误文案", async () => {
    const { api } = setup();
    api.mockRejectedValueOnce(apiError(ErrorCode.NOT_FOUND, "这个任务没有评审记录"));
    const council = await load();
    await council.refresh(G7);
    expect(council.entryOf(G7)).toEqual({ run: null, state: "missing", error: "" });
  });

  it("别的错误（网络、500）：没有记录时是 error，带服务端的话；不抛", async () => {
    const { api } = setup();
    api.mockRejectedValueOnce(apiError(ErrorCode.INTERNAL, "内部错误"));
    const council = await load();
    await expect(council.refresh(G7)).resolves.toBeUndefined();
    expect(council.entryOf(G7)).toEqual({ run: null, state: "error", error: "内部错误" });
  });

  it("刷新失败但手里有上一次的记录：保留记录（仍是 ready），错误文案另放；下一次成功就清掉", async () => {
    const { api } = setup();
    api.mockResolvedValueOnce(run("9", { status: "running" }));
    const council = await load();
    await council.refresh(G7);
    api.mockRejectedValueOnce(new Error("网络断了"));
    await council.refresh(G7);
    expect(council.entryOf(G7)).toMatchObject({ state: "ready", error: "网络断了", run: { id: "9", status: "running" } });

    api.mockResolvedValueOnce(run("9", { status: "done" }));
    await council.refresh(G7);
    expect(council.entryOf(G7)).toMatchObject({ state: "ready", error: "", run: { status: "done" } });
  });

  it("读到 404 之后记录建起来了：下一次刷新就读到（missing 不是终态）", async () => {
    const { api } = setup();
    api.mockRejectedValueOnce(apiError(ErrorCode.NOT_FOUND));
    const council = await load();
    await council.refresh(G7);
    expect(council.entryOf(G7).state).toBe("missing");
    api.mockResolvedValueOnce(run("9"));
    await council.refresh(G7);
    expect(council.entryOf(G7)).toMatchObject({ state: "ready", run: { id: "9" } });
  });

  it("已有记录时刷新不回到 loading（轮询每次都闪一下骨架屏就没法看了）", async () => {
    const { api } = setup();
    api.mockResolvedValueOnce(run("9"));
    const council = await load();
    await council.refresh(G7);

    let release!: (value: unknown) => void;
    api.mockImplementationOnce(() => new Promise(resolve => { release = resolve; }));
    const pending = council.refresh(G7);
    expect(council.entryOf(G7).state).toBe("ready"); // 在途中，仍然是上一次的记录
    release(run("9", { status: "done" }));
    await pending;
    expect(council.entryOf(G7).run).toMatchObject({ status: "done" });
  });

  it("第一次读在途时是 loading", async () => {
    const { api } = setup();
    let release!: (value: unknown) => void;
    api.mockImplementationOnce(() => new Promise(resolve => { release = resolve; }));
    const council = await load();
    const pending = council.refresh(G7);
    expect(council.entryOf(G7)).toMatchObject({ run: null, state: "loading" });
    release(run("9"));
    await pending;
  });

  it("在途时再请求只是「读完再读一遍」：不并发，且最终以更晚发出的那次为准", async () => {
    const { api } = setup();
    let release!: (value: unknown) => void;
    api.mockImplementationOnce(() => new Promise(resolve => { release = resolve; }));
    api.mockResolvedValueOnce(run("9", { status: "done" }));
    const council = await load();

    const first = council.refresh(G7);
    const second = council.refresh(G7);
    expect(callsTo(api, PATH_G7)).toBe(1); // 没有并发的第二个请求
    release(run("9", { status: "running" })); // 更早发出的旧响应
    await Promise.all([first, second]);

    expect(callsTo(api, PATH_G7)).toBe(2);
    expect(council.entryOf(G7).run).toMatchObject({ status: "done" }); // 旧响应没有盖掉新的
  });

  it("单飞按目标分开：两场会同时读，互不等待", async () => {
    const { api } = setup();
    api.mockImplementation(async (url: string) => run(url.includes("/7/") ? "70" : "80"));
    const council = await load();
    await Promise.all([council.refresh(G7), council.refresh({ generationId: "8" })]);
    expect(callsTo(api, PATH_G7)).toBe(1);
    expect(callsTo(api, "/generations/8/council")).toBe(1);
  });

  it("ensure：有记录用缓存（不请求）；没有、或者是 missing 就读一次", async () => {
    const { api } = setup();
    api.mockResolvedValue(run("9"));
    const council = await load();
    await council.ensure(G7);
    expect(callsTo(api, PATH_G7)).toBe(1);
    await council.ensure(G7);
    expect(callsTo(api, PATH_G7)).toBe(1); // 已经有了

    api.mockRejectedValueOnce(apiError(ErrorCode.NOT_FOUND));
    await council.ensure({ generationId: "8" });
    expect(council.entryOf({ generationId: "8" }).state).toBe("missing");
    await council.ensure({ generationId: "8" });
    expect(callsTo(api, "/generations/8/council")).toBe(2); // missing 还会再问（那场会也许刚建起来）
  });
});

describe("评审会 store：盯梢", () => {
  it("立刻读一次，之后按间隔读；引用计数，最后一个退订才真的停；重复退订不扣别人的", async () => {
    const { api } = setup();
    api.mockResolvedValue(run("9"));
    const council = await load();
    const stopA = council.watchRun(G7);
    const stopB = council.watchRun(G7);
    await flush();
    expect(callsTo(api, PATH_G7)).toBe(2); // 单飞：不并发；第二个人加入时「读完这次再读一遍」
    const base = callsTo(api, PATH_G7);

    await vi.advanceTimersByTimeAsync(1_500);
    expect(callsTo(api, PATH_G7)).toBe(base + 1); // 两个人盯，一个定时器：每个间隔只读一次

    stopA();
    stopA(); // 重复退订无效
    await vi.advanceTimersByTimeAsync(1_500);
    expect(callsTo(api, PATH_G7)).toBe(base + 2); // 还有一个在盯

    stopB();
    await vi.advanceTimersByTimeAsync(30_000);
    expect(callsTo(api, PATH_G7)).toBe(base + 2); // 全部退订：不再读
    expect(vi.getTimerCount()).toBe(0); // 定时器真的清掉了，不是留着空转
  });

  it("页面隐藏时定时器不读；回到前台下一个间隔继续", async () => {
    const { api } = setup();
    api.mockResolvedValue(run("9"));
    const doc = { visibilityState: "visible" };
    vi.stubGlobal("document", doc);
    const council = await load();
    const stop = council.watchRun(G7);
    await flush();
    const start = callsTo(api, PATH_G7);

    doc.visibilityState = "hidden";
    await vi.advanceTimersByTimeAsync(30_000);
    expect(callsTo(api, PATH_G7)).toBe(start); // 隐藏中：一次都不读

    doc.visibilityState = "visible";
    await vi.advanceTimersByTimeAsync(1_500);
    expect(callsTo(api, PATH_G7)).toBe(start + 1);
    stop();
  });

  it("落定了自动退订自己（stopWhen），不影响别人；退订之后不再读", async () => {
    const { api } = setup();
    api.mockResolvedValue(run("9", { status: "running" }));
    const council = await load();
    const settled = (entry: Entry) => entry.run?.status === "done";
    const stopDrawer = council.watchRun(G7, settled);
    const stopChip = council.watchRun(G7); // 节点角标：自己管什么时候退订
    await vi.advanceTimersByTimeAsync(3_000);
    const before = callsTo(api, PATH_G7);
    expect(before).toBeGreaterThanOrEqual(3);

    api.mockResolvedValue(run("9", { status: "done" }));
    await vi.advanceTimersByTimeAsync(1_500); // 这一轮读到 done：抽屉那份自动退订
    const afterDone = callsTo(api, PATH_G7);
    await vi.advanceTimersByTimeAsync(3_000);
    expect(callsTo(api, PATH_G7)).toBe(afterDone + 2); // 节点角标还在盯，所以仍在读

    stopChip(); // 最后一个退订，定时器停
    await vi.advanceTimersByTimeAsync(30_000);
    expect(callsTo(api, PATH_G7)).toBe(afterDone + 2);
    stopDrawer(); // 已经自动退订过：再调用无害
  });

  it("所有人都落定之后定时器停掉（不是继续空转）", async () => {
    const { api } = setup();
    api.mockResolvedValue(run("9", { status: "done" }));
    const council = await load();
    council.watchRun(G7, entry => entry.run?.status === "done");
    await vi.advanceTimersByTimeAsync(30_000);
    expect(callsTo(api, PATH_G7)).toBe(1); // 第一次读到就落定，之后一次都不再读
    expect(vi.getTimerCount()).toBe(0);
  });

  it("盯到一半就退订：在途的读取回来之后不报错、读到的照样记下、不再继续读", async () => {
    const { api } = setup();
    let release!: (value: unknown) => void;
    api.mockImplementationOnce(() => new Promise(resolve => { release = resolve; }));
    const council = await load();
    const stop = council.watchRun(G7);
    stop();
    release(run("9"));
    await flush();
    expect(council.entryOf(G7).run).toMatchObject({ id: "9" });
    await vi.advanceTimersByTimeAsync(30_000);
    expect(callsTo(api, PATH_G7)).toBe(1);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("新来的人马上有数据，也让已经落定的条目立刻把他退订掉", async () => {
    const { api } = setup();
    api.mockResolvedValue(run("9", { status: "done" }));
    const council = await load();
    await council.refresh(G7);
    const before = callsTo(api, PATH_G7);
    const stop = council.watchRun(G7, entry => entry.run?.status === "done");
    await flush();
    expect(callsTo(api, PATH_G7)).toBe(before + 1);
    await vi.advanceTimersByTimeAsync(30_000);
    expect(callsTo(api, PATH_G7)).toBe(before + 1);
    stop();
  });

  it("盯的是不同的会就各有各的定时器与退订", async () => {
    const { api } = setup();
    api.mockImplementation(async () => run("9"));
    const council = await load();
    const stop7 = council.watchRun(G7);
    const stop8 = council.watchRun({ generationId: "8" });
    await flush();
    stop7();
    const c7 = callsTo(api, PATH_G7);
    const c8 = callsTo(api, "/generations/8/council");
    await vi.advanceTimersByTimeAsync(3_000);
    expect(callsTo(api, PATH_G7)).toBe(c7); // 7 退订了
    expect(callsTo(api, "/generations/8/council")).toBe(c8 + 2); // 8 还在盯
    stop8();
  });

  it("盯梢读失败不会中断：下一个间隔继续读", async () => {
    const { api } = setup();
    api.mockRejectedValueOnce(new Error("抖了一下"));
    api.mockResolvedValue(run("9", { status: "running" }));
    const council = await load();
    const stop = council.watchRun(G7);
    await flush();
    expect(council.entryOf(G7).state).toBe("error");
    await vi.advanceTimersByTimeAsync(1_500);
    expect(council.entryOf(G7)).toMatchObject({ state: "ready", error: "" });
    stop();
  });
});

describe("评审会 store：抽屉", () => {
  it("open 记下要看哪一场会，close 清掉；换一场直接覆盖", async () => {
    setup();
    const council = await load();
    expect(council.openTarget).toBeNull();
    council.open(G7);
    expect(council.openTarget).toEqual(G7);
    council.open({ runId: "9" });
    expect(council.openTarget).toEqual({ runId: "9" });
    council.close();
    expect(council.openTarget).toBeNull();
  });
});
