/**
 * 【太行二开】嵌入模式：工作台右侧用 iframe 装画布页（`/video/canvas/{id}?embed=1`）。
 * 这里把嵌入态的画布收拾干净——不要它自带的 Agent 面板（对话在左边）、也不要面板开关按钮。
 *
 * ⚠️ 只在「确实被嵌在 iframe 里 且 带 embed=1」时生效；单独打开 embed=1 的地址不动。
 * ⚠️ 面板开合直接改 store 的 ref、不走 setPanelOpen：后者会把状态写进本地偏好，
 *    把用户在别处的画布页也关掉。
 */
import { HOST_EVENT } from "~/utils/desktopBridge";

function embedded(): boolean {
  try {
    return window.self !== window.top && new URLSearchParams(location.search).get("embed") === "1";
  } catch {
    // 跨域读 top 会抛错：能抛说明确实在 iframe 里，但我们的 iframe 一定同源，按“不是”处理最稳。
    return false;
  }
}

/**
 * 宿主事件改由父窗口转发。Wails 把实时事件推给**顶层页面**，iframe 里的 `window.runtime.EventsOn` 永远收不到
 * （画布页在 iframe 里就不会实时长出智能体写的节点）。工作台页订阅宿主事件后用 postMessage 转进来，
 * 这里把 `EventsOn(xtv:event)` 接到这条通道上；realtime store 的分发逻辑原样不动。
 * 只信同源且来自父窗口的消息。
 */
function bridgeHostEvents() {
  const listeners = new Set<(...data: unknown[]) => void>();
  window.addEventListener("message", (event: MessageEvent) => {
    if (event.origin !== location.origin || event.source !== window.parent) return;
    const msg = event.data as { tt?: string; topic?: unknown; payload?: unknown } | null;
    if (msg?.tt !== "host-event" || typeof msg.topic !== "string") return;
    for (const cb of [...listeners]) cb({ topic: msg.topic, payload: msg.payload });
  });
  const host = window as unknown as { runtime?: Record<string, unknown> };
  host.runtime = {
    ...(host.runtime ?? {}),
    EventsOn: (name: string, cb: (...data: unknown[]) => void) => {
      if (name !== HOST_EVENT) return () => undefined;
      listeners.add(cb);
      return () => { listeners.delete(cb); };
    }
  };
}

export default defineNuxtPlugin((nuxtApp) => {
  if (!embedded()) return;
  bridgeHostEvents();
  document.documentElement.classList.add("tt-embed");
  const style = document.createElement("style");
  // 画布页对「视口 < 1024px」一律显示「请使用桌面设备」（canvas.css 的移动端块），而工作台右侧的 iframe
  // 通常就比 1024 窄：嵌入态把那条规则撤销，并收起左侧栏（预览用，要完整工具栏点「全屏画布」）。
  style.textContent = [
    ".tt-embed .agent-panel, .tt-embed .agent-toggle { display: none !important; }",
    ".tt-embed .canvas-app { min-width: 0; display: grid; grid-template-columns: 0 minmax(0, 1fr) 0 !important; }",
    ".tt-embed .canvas-topbar, .tt-embed .sidebar-open, .tt-embed .gate-badge { display: none !important; }",
    ".tt-embed .canvas-stage { display: block; }",
    ".tt-embed .canvas-sidebar, .tt-embed .canvas-mobile-block { display: none !important; }",
    ".tt-embed .canvas-ops-toast { top: 14px; bottom: auto; }"
  ].join("\n");
  document.head.appendChild(style);
  // ⚠️ 动态加载：直接用自动导入的 useAgentStore 会把整个 agent store 拖进首屏包（实测 +5.8 KB gzip），
  //    而这段只在嵌入态才跑。
  nuxtApp.hook("app:mounted", async () => {
    const { useAgentStore: agentStore } = await import("~/stores/agent");
    const agent = agentStore();
    watch(() => agent.panelOpen, (open) => { if (open) agent.panelOpen = false; }, { immediate: true, flush: "sync" });
  });
});
