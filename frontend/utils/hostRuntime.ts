/**
 * Wails v3 宿主的垫片。
 *
 * 业务代码（`utils/desktopBridge.ts` 及其调用方）读的是 Wails v2 时代的全局：
 * `window.go.app.App.<方法>` 与 `window.runtime.{EventsOn, BrowserOpenURL}`。
 * v3 没有这两个全局，运行时是一个 ES 模块（`/wails/runtime.js`，由宿主的资源服务提供），调用走
 * `Call.ByName("<包路径>.<类型>.<方法>")`。这里在宿主里把前者按后者垫起来，业务代码一行不用改。
 *
 * 只在宿主页面里装：浏览器直接打开开发服务器时没有 `/wails/runtime.js`，什么都不做，行为与以前一致。
 */

/** 绑定的 Go 类型的全限定名前缀（`app.App` 的包路径 + 类型名）。 */
export const HOST_SERVICE = "github.com/li904338203/tabtv/app.App";

/** 前端会调用的宿主方法（与 `utils/desktopBridge.ts` 的 HostApp 一致）。 */
export const HOST_METHODS = [
  "GetStartupError",
  "RetryStartup",
  "CheckUpdate",
  "InstallUpdate",
  "OpenDataDir",
  "OpenLogDir"
] as const;

/** v3 运行时里用到的那一小部分。 */
export interface WailsRuntime {
  Call: { ByName(name: string, ...args: unknown[]): Promise<unknown> };
  Events: { On(name: string, cb: (ev: { data?: unknown }) => void): () => void };
  Browser: { OpenURL(url: string): Promise<void> | void };
}

/** 页面是否由 Wails 宿主提供：Windows 是 http://wails.localhost，macOS / Linux 是 wails://localhost。 */
export function isWailsHostPage(loc: Pick<Location, "hostname" | "protocol">): boolean {
  return loc.hostname === "wails.localhost" || loc.protocol === "wails:";
}

/** 取 v3 运行时。单独拆出来，测试里可以换成替身。 */
export async function loadWailsRuntime(): Promise<WailsRuntime> {
  // 变量路径 + vite-ignore：打包时不去解析它，运行时由宿主的资源服务提供。
  const url = "/wails/runtime.js";
  return (await import(/* @vite-ignore */ url)) as WailsRuntime;
}

/**
 * 在宿主里装垫片，返回是否装上。已经有 `window.go`（测试替身、将来的别的宿主）时不覆盖。
 * 失败（拿不到运行时）也不抛：页面照常打开，只是拿不到宿主能力，与浏览器里一致。
 */
export async function installHostShim(
  win: Window & typeof globalThis = window,
  load: () => Promise<WailsRuntime> = loadWailsRuntime
): Promise<boolean> {
  const w = win as unknown as { go?: unknown; runtime?: unknown };
  if (w.go) return false;
  if (!isWailsHostPage(win.location)) return false;
  let rt: WailsRuntime;
  try {
    rt = await load();
  } catch {
    return false;
  }
  const App: Record<string, (...args: unknown[]) => Promise<unknown>> = {};
  for (const name of HOST_METHODS) {
    App[name] = (...args: unknown[]) => rt.Call.ByName(`${HOST_SERVICE}.${name}`, ...args);
  }
  w.go = { app: { App } };
  w.runtime = {
    // v3 的事件回调收到的是 { name, data, sender }；v2 时代的订阅者要的是载荷本身。
    EventsOn: (name: string, cb: (...data: unknown[]) => void) => rt.Events.On(name, (ev) => cb(ev?.data)),
    BrowserOpenURL: (url: string) => void rt.Browser.OpenURL(url)
  };
  return true;
}
