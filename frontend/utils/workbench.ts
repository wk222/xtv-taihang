import { agentCanvasViewPath, agentChatPath, parseNodeParam, parseSessionParam } from "./agentChat";

/**
 * 【太行二开】工作台（左：Agent 对话，右：实时画布）的纯函数：路由、重定向规则、分栏宽度、偏好记忆。
 *
 * 画布嵌在 iframe 里（`/video/canvas/{id}?embed=1`）：iframe 是独立文档，画布 store / 自动保存 / 实时订阅
 * 都在它自己那一份里，与左侧对话页互不干扰；画布本来就是多人协作（版本化 ops），智能体写入和你手动改
 * 走同一条路，所以右侧不需要“只读”，也不用动上游的画布页。
 */

export const WORKBENCH_PREF_KEY = "taihang:workbench";
export const WORKBENCH_SPLIT_KEY = "taihang:workbench-split";

/** 左栏（对话）占整行的比例范围与默认值。 */
export const SPLIT_MIN = 0.28;
export const SPLIT_MAX = 0.72;
export const SPLIT_DEFAULT = 0.44;

export function workbenchPath(projectId: string, options: { sessionId?: string | null; nodeIds?: string[] } = {}): string {
  const query: string[] = [];
  if (options.sessionId) query.push(`session=${encodeURIComponent(options.sessionId)}`);
  const nodes = agentCanvasNodes(options.nodeIds);
  if (nodes.length) query.push(`node=${nodes.join(",")}`);
  return `/video/workbench/${encodeURIComponent(projectId)}${query.length ? `?${query.join("&")}` : ""}`;
}

/** 复用画布页对 `?node=` 的解析规则（安全字符、去重、≤20）。 */
function agentCanvasNodes(ids: string[] | undefined): string[] {
  return parseNodeParam((ids ?? []).join(","));
}

/** 右侧 iframe 的地址：画布页 + `embed=1`（嵌入模式见 `plugins/10.embed.client.ts`），可带 `node=` 定位。 */
export function embedCanvasPath(projectId: string, nodeIds: string[] = []): string {
  const base = agentCanvasViewPath(projectId, { nodeIds });
  return `${base}${base.includes("?") ? "&" : "?"}embed=1`;
}

/** 「全屏画布」：回到上游的画布页（带 classic=1，重定向规则不再拦它）。 */
export function classicCanvasPath(projectId: string, sessionId?: string | null): string {
  const base = agentCanvasViewPath(projectId, { sessionId });
  return `${base}${base.includes("?") ? "&" : "?"}classic=1`;
}

/** 「全屏对话」：回到上游的对话页（带 classic=1）。 */
export function classicChatPath(projectId: string, sessionId?: string | null): string {
  const base = agentChatPath(projectId, sessionId);
  return `${base}${base.includes("?") ? "&" : "?"}classic=1`;
}

function firstString(raw: unknown): string | undefined {
  const value = Array.isArray(raw) ? raw[0] : raw;
  return typeof value === "string" ? value : undefined;
}

export function isEmbedQuery(query: Record<string, unknown>): boolean {
  return firstString(query.embed) === "1";
}

/**
 * 路由重定向：开着工作台时，把「全屏对话页」与「带会话的画布页」（创造页发送后落在这里）改走工作台。
 * 返回要去的地址，不需要改写返回 null。
 *
 * - 嵌入模式（`embed=1`）和 `classic=1` 一律放行（否则 iframe 里的画布会被重定向成工作台，套娃）。
 * - 直接打开项目（画布页没有 `session`）也进工作台：新手面对一整块空画布不知道从哪下手，
 *   默认先跟智能体说话、右边看画布；真要手动搭，工作台右上角「全屏画布」（classic=1）一键进去。
 */
export function workbenchRedirect(path: string, query: Record<string, unknown>, enabled: boolean): string | null {
  if (!enabled) return null;
  if (isEmbedQuery(query) || firstString(query.classic) === "1") return null;
  const chat = /^\/video\/chat\/([^/?#]+)\/?$/.exec(path);
  const canvas = /^\/video\/canvas\/([^/?#]+)\/?$/.exec(path);
  const match = chat ?? canvas;
  if (!match) return null;
  const sessionId = parseSessionParam(query.session);
  const nodeRaw = firstString(query.node);
  const nodeIds = nodeRaw ? nodeRaw.split(",") : [];
  return workbenchPath(decodeURIComponent(match[1]!), { sessionId, nodeIds });
}

// ---------------------------------------------------------------- 偏好与分栏

type ReadStorage = Pick<Storage, "getItem"> | undefined;
type WriteStorage = Pick<Storage, "getItem" | "setItem"> | undefined;

/** 工作台开关：默认开；只有明确存过 "0" 才是关。 */
export function readWorkbenchPref(storage: ReadStorage): boolean {
  try {
    return storage?.getItem(WORKBENCH_PREF_KEY) !== "0";
  } catch {
    return true;
  }
}

export function writeWorkbenchPref(storage: WriteStorage, on: boolean) {
  try {
    storage?.setItem(WORKBENCH_PREF_KEY, on ? "1" : "0");
  } catch {
    // 隐私模式写不进去：下次不记得而已。
  }
}

export function clampSplit(ratio: number): number {
  if (!Number.isFinite(ratio)) return SPLIT_DEFAULT;
  return Math.min(SPLIT_MAX, Math.max(SPLIT_MIN, ratio));
}

export function readSplit(storage: ReadStorage): number {
  try {
    const raw = storage?.getItem(WORKBENCH_SPLIT_KEY);
    if (raw == null) return SPLIT_DEFAULT;
    return clampSplit(Number(raw));
  } catch {
    return SPLIT_DEFAULT;
  }
}

export function writeSplit(storage: WriteStorage, ratio: number) {
  try {
    storage?.setItem(WORKBENCH_SPLIT_KEY, String(clampSplit(ratio)));
  } catch {
    // 同上。
  }
}
