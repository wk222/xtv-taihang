/**
 * 【太行二开】工作台重定向：全屏对话页、以及创造页发送后落到的「带会话的画布页」，改走分屏工作台
 * （左对话 + 右实时画布）。规则与开关见 `utils/workbench.ts`。
 *
 * 先用一个便宜的前缀判断挡掉绝大多数路由，命中了才动态加载规则文件：全局中间件在首屏包里，
 * 不能把 agentChat / agentMessages 这条依赖链带进去（包体积检查）。
 */
export default defineNuxtRouteMiddleware(async (to) => {
  if (import.meta.server) return;
  if (!to.path.startsWith("/video/chat/") && !to.path.startsWith("/video/canvas/")) return;
  const { readWorkbenchPref, workbenchRedirect } = await import("~/utils/workbench");
  const target = workbenchRedirect(to.path, to.query, readWorkbenchPref(localStorage));
  if (target) return navigateTo(target, { replace: true });
});
