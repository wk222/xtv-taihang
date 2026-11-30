/**
 * 【太行二开】给「批准 / 驳回 / 改闸门策略 / 改设置」这几类写请求自动带上批准口令请求头。
 * 只在本机浏览器里存了口令才生效；桌面版没有口令，这个插件什么都不做。
 * 入口包体积：只引一个很小的纯函数文件。
 */
import { APPROVE_SECRET_HEADER, needsApproveHeader, readApproveSecret } from "~/utils/approveSecret";

export default defineNuxtPlugin(() => {
  const w = window as unknown as { __xtvApproveHook?: boolean };
  if (w.__xtvApproveHook) return;
  w.__xtvApproveHook = true;
  const original = window.fetch.bind(window);
  window.fetch = (input: RequestInfo | URL, init?: RequestInit) => {
    const secret = readApproveSecret();
    if (!secret) return original(input, init);
    const req = input instanceof Request ? input : undefined;
    const method = init?.method ?? req?.method ?? "GET";
    const rawUrl = req?.url ?? (input instanceof URL ? input.href : String(input));
    let path = rawUrl;
    try {
      const u = new URL(rawUrl, window.location.href);
      if (u.origin !== window.location.origin) return original(input, init);
      path = u.pathname;
    } catch {
      return original(input, init);
    }
    if (!needsApproveHeader(method, path)) return original(input, init);
    const headers = new Headers(init?.headers ?? req?.headers);
    headers.set(APPROVE_SECRET_HEADER, secret);
    return original(input, { ...init, headers });
  };
});
