/**
 * 【太行二开】批准口令（浏览器端）。
 *
 * 后端用环境变量 XTV_APPROVE_SECRET 给「批准 / 驳回 / 改闸门策略 / 改设置」加了口令（见
 * backend/desktop/approve_guard.go）。桌面版没有 TCP 监听、不需要口令；只有「无窗口后端 + 浏览器」
 * 这种用法才会遇到：在设置里填一次口令，之后这几类写请求自动带上请求头。
 *
 * 口令只存在本机浏览器的 localStorage，不进任何接口、不进日志。
 * 下面的 `needsApproveHeader` 要和后端 `needsApproveSecret` 保持同一套规则（两边都有测试钉住）。
 */
export const APPROVE_SECRET_KEY = "xtv:approveSecret";
export const APPROVE_SECRET_HEADER = "X-Xtv-Approve-Secret";

export function readApproveSecret(storage: Pick<Storage, "getItem"> | undefined = globalThis.localStorage): string {
  try {
    return storage?.getItem(APPROVE_SECRET_KEY) ?? "";
  } catch {
    return "";
  }
}

export function writeApproveSecret(value: string, storage: Pick<Storage, "setItem" | "removeItem"> | undefined = globalThis.localStorage): void {
  try {
    if (value) storage?.setItem(APPROVE_SECRET_KEY, value);
    else storage?.removeItem(APPROVE_SECRET_KEY);
  } catch {
    /* 隐私模式等写不进去：忽略，用户会看到后端的 403 提示 */
  }
}

/** 该请求是不是「花钱的决定 / 改花钱规则」。path 是 URL 的路径部分（可含查询串，会被去掉）。 */
export function needsApproveHeader(method: string, path: string): boolean {
  const m = method.toUpperCase();
  if (m === "GET" || m === "HEAD" || m === "OPTIONS") return false;
  const base = "/api/v1";
  let p = path.split("?")[0]!.replace(/\/+$/, "");
  if (!p.startsWith(base)) return false;
  p = p.slice(base.length);
  if (p === "/settings" || p === "/gate" || p.startsWith("/gate/")) return true;
  if (p.startsWith("/generations/")) return p.endsWith("/approve") || p.endsWith("/reject");
  return false;
}
