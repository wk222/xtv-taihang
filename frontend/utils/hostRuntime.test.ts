// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { hostApp, onHostEvent, openExternal } from "./desktopBridge";
import { HOST_METHODS, HOST_SERVICE, installHostShim, isWailsHostPage, type WailsRuntime } from "./hostRuntime";

function fakeRuntime() {
  const handlers = new Map<string, (ev: { data?: unknown }) => void>();
  const calls: Array<{ name: string; args: unknown[] }> = [];
  const opened: string[] = [];
  const rt: WailsRuntime = {
    Call: {
      ByName: async (name, ...args) => {
        calls.push({ name, args });
        return name.endsWith("GetStartupError") ? { reason: "启动失败", detail: "x", dataDir: "/d", logDir: "/d/logs" } : null;
      }
    },
    Events: {
      On: (name, cb) => {
        handlers.set(name, cb);
        return () => handlers.delete(name);
      }
    },
    Browser: { OpenURL: (url) => void opened.push(url) }
  };
  return { rt, handlers, calls, opened };
}

/** 一个带宿主地址的 window 替身（jsdom 的 location 改不了，换整个对象）。 */
function hostWindow(hostname: string, protocol = "http:") {
  return { location: { hostname, protocol } } as unknown as Window & typeof globalThis;
}

describe("hostRuntime：Wails v3 垫片", () => {
  afterEach(() => {
    delete (window as unknown as { go?: unknown }).go;
    delete (window as unknown as { runtime?: unknown }).runtime;
  });

  it("只认宿主页面：Windows 的 wails.localhost 与 macOS / Linux 的 wails: 协议", () => {
    expect(isWailsHostPage({ hostname: "wails.localhost", protocol: "http:" })).toBe(true);
    expect(isWailsHostPage({ hostname: "localhost", protocol: "wails:" })).toBe(true);
    expect(isWailsHostPage({ hostname: "localhost", protocol: "http:" })).toBe(false);
    expect(isWailsHostPage({ hostname: "wails.localhost.evil.com", protocol: "https:" })).toBe(false);
  });

  it("浏览器里直接打开开发服务器：不装、不去加载运行时", async () => {
    const load = vi.fn();
    const win = hostWindow("localhost");
    expect(await installHostShim(win, load)).toBe(false);
    expect((win as unknown as { go?: unknown }).go).toBeUndefined();
    expect(load).not.toHaveBeenCalled();
  });

  it("已有 window.go（替身 / 别的宿主）时不覆盖", async () => {
    const existing = { app: { App: {} } };
    const win = hostWindow("wails.localhost");
    (win as unknown as { go: unknown }).go = existing;
    const load = vi.fn();
    expect(await installHostShim(win, load)).toBe(false);
    expect((win as unknown as { go: unknown }).go).toBe(existing);
    expect(load).not.toHaveBeenCalled();
  });

  it("运行时加载失败：不抛，页面照常，只是没有宿主能力", async () => {
    const win = hostWindow("wails.localhost");
    expect(await installHostShim(win, async () => { throw new Error("404"); })).toBe(false);
    expect((win as unknown as { go?: unknown }).go).toBeUndefined();
  });

  it("装好之后 hostApp() 能取到，每个方法按全限定名走 Call.ByName", async () => {
    const { rt, calls } = fakeRuntime();
    // desktopBridge 读的是全局 window，所以这里装到真实的 window 上，并让它认作宿主页面。
    const win = Object.assign(window, { location: window.location });
    const spy = vi.spyOn(window, "location", "get").mockReturnValue({ hostname: "wails.localhost", protocol: "http:" } as Location);
    try {
      expect(await installHostShim(win, async () => rt)).toBe(true);
    } finally {
      spy.mockRestore();
    }
    const host = hostApp();
    expect(host).not.toBeNull();
    expect(await host!.GetStartupError()).toEqual({ reason: "启动失败", detail: "x", dataDir: "/d", logDir: "/d/logs" });
    await host!.RetryStartup();
    await host!.OpenLogDir?.();
    expect(calls.map((c) => c.name)).toEqual([
      `${HOST_SERVICE}.GetStartupError`,
      `${HOST_SERVICE}.RetryStartup`,
      `${HOST_SERVICE}.OpenLogDir`
    ]);
    // 垫片的方法清单要覆盖 HostApp 声明的全部方法，否则调用方拿到 undefined。
    for (const name of HOST_METHODS) expect(typeof (host as unknown as Record<string, unknown>)[name]).toBe("function");
  });

  it("事件：v3 的 {data} 被拆成载荷交给订阅者，取消订阅有效", async () => {
    const { rt, handlers } = fakeRuntime();
    const spy = vi.spyOn(window, "location", "get").mockReturnValue({ hostname: "wails.localhost", protocol: "http:" } as Location);
    try {
      await installHostShim(window, async () => rt);
    } finally {
      spy.mockRestore();
    }
    const got: Array<[string, unknown]> = [];
    const off = onHostEvent((topic, payload) => got.push([topic, payload]));
    expect(off).not.toBeNull();
    handlers.get("tabtv:event")!({ data: { topic: "project:1", payload: { a: 1 } } });
    expect(got).toEqual([["project:1", { a: 1 }]]);
    off!();
    expect(handlers.has("tabtv:event")).toBe(false);
  });

  it("用系统浏览器打开地址走 Browser.OpenURL", async () => {
    const { rt, opened } = fakeRuntime();
    const spy = vi.spyOn(window, "location", "get").mockReturnValue({ hostname: "wails.localhost", protocol: "http:" } as Location);
    try {
      await installHostShim(window, async () => rt);
    } finally {
      spy.mockRestore();
    }
    openExternal("https://example.com/x");
    expect(opened).toEqual(["https://example.com/x"]);
  });
});
