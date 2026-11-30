/**
 * 在宿主（Wails v3）里先把 `window.go` / `window.runtime` 垫起来，再让别的插件读它们。
 * 文件名的 `00.` 前缀保证它排在 `startup.client.ts` 等插件之前；Nuxt 会等这个异步插件结束才跑下一个。
 * 垫片的来龙去脉见 `utils/hostRuntime.ts`。
 */
export default defineNuxtPlugin(async () => {
  await installHostShim();
});
