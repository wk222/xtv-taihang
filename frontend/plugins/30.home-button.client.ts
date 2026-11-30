/**
 * 【太行二开】画布页左上角加一个看得见的「‹ 首页」按钮。
 *
 * 为什么：上游画布页只有 logo 是返回入口（而且回到的是「项目列表」不是首页），第一次用的人不知道它能点，
 * 进了画布就像被困住了。桌面版没有浏览器的后退按钮，更需要一个明说的出口。
 *
 * 做法：不改上游的 CanvasBoard.vue（补丁名额已满）。画布顶栏渲染出来后，往 `.canvas-project` 最前面插一个按钮，
 * 点击走前端路由回 `/create`；离开画布页时 Vue 会把顶栏整个卸掉，按钮跟着没，不留残余。
 * 嵌在工作台 iframe 里（embed=1）不加：那里顶栏本来就隐藏了。
 */
import type { Router } from "vue-router";

const HOME_PATH = "/create";
const WORKBENCH_PREF_KEY = "taihang:workbench"; // 与 utils/workbench.ts 同值；这里不引它，免得把对话链路拖进首屏包
const CLASS = "tt-home-btn";

function embedded(): boolean {
  try {
    return window.self !== window.top || new URLSearchParams(location.search).get("embed") === "1";
  } catch {
    return true; // 跨域读 top 抛错说明被嵌着
  }
}

function addStyle() {
  const style = document.createElement("style");
  style.textContent = [
    `.${CLASS} { flex: 0 0 auto; display: inline-flex; align-items: center; gap: 2px; height: 26px; margin-right: 6px; padding: 0 9px 0 6px;`,
    "  border: 1px solid var(--portal-line, #e5e7eb); border-radius: 13px; background: var(--portal-surface-2, #fff);",
    "  color: var(--portal-text-soft, #374151); font-size: 12px; line-height: 1; cursor: pointer; white-space: nowrap; }",
    `.${CLASS}:hover { background: var(--portal-hover, #f3f4f6); color: var(--portal-text, #111827); }`,
    `.${CLASS} b { font-size: 15px; font-weight: 500; margin-top: -1px; }`
  ].join("\n");
  document.head.appendChild(style);
}

export default defineNuxtPlugin((nuxtApp) => {
  if (embedded()) return;
  const router = nuxtApp.$router as Router;
  addStyle();

  const place = () => {
    const bar = document.querySelector<HTMLElement>(".canvas-project");
    if (!bar || bar.querySelector(`.${CLASS}`)) return;
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = CLASS;
    btn.title = "返回首页";
    btn.innerHTML = "<b>‹</b>首页";
    btn.addEventListener("click", () => { void router.push(HOME_PATH); });
    // 「工作台」：回到左对话右画布（默认入口）。写偏好 "1"：用户若点过「关闭分屏」，这里顺手重新打开。
    const wb = document.createElement("button");
    wb.type = "button";
    wb.className = CLASS;
    wb.title = "回到工作台（左边跟智能体对话，右边看画布）";
    wb.textContent = "工作台";
    wb.addEventListener("click", () => {
      const m = /^\/video\/canvas\/([^/?#]+)/.exec(router.currentRoute.value.path);
      if (!m) return;
      try { localStorage.setItem(WORKBENCH_PREF_KEY, "1"); } catch { /* 隐私模式写不进去就算了 */ }
      void router.push(`/video/workbench/${m[1]}`);
    });
    bar.insertBefore(wb, bar.firstChild);
    bar.insertBefore(btn, bar.firstChild);
  };

  nuxtApp.hook("app:mounted", () => {
    // 画布页是异步加载项目后才渲染顶栏：盯着 DOM，出现了就补；只在画布路由下才查，别的页面零开销。
    const obs = new MutationObserver(() => {
      if (router.currentRoute.value.path.startsWith("/video/canvas/")) place();
    });
    obs.observe(document.body, { childList: true, subtree: true });
  });
});
