// 连到 WebView2 的远程调试口，在桌面版页面里执行一段表达式并打印结果（排查白屏/黑屏用）。
// 启动桌面版前设置：$env:WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS='--remote-debugging-port=9222'
// 用法：node cdp_eval.mjs "<表达式>" [端口]   （Node 22+ 自带 WebSocket）
// 表达式以 @ 开头时从文件读（避开 PowerShell 的引号转义）
let expr = process.argv[2] ?? "location.href";
if (expr.startsWith("@")) expr = (await import("node:fs")).readFileSync(expr.slice(1), "utf8");
const port = process.argv[3] ?? "9222";
const list = await (await fetch(`http://127.0.0.1:${port}/json`)).json();
const page = list.find((t) => t.type === "page");
if (!page) { console.log("没有 page 目标", JSON.stringify(list)); process.exit(1); }
console.log("page:", page.url);
const ws = new WebSocket(page.webSocketDebuggerUrl);
let id = 0; const pending = new Map(); const logs = [];
const send = (method, params = {}) => new Promise((res) => { const i = ++id; pending.set(i, res); ws.send(JSON.stringify({ id: i, method, params })); });
ws.onmessage = (m) => {
  const d = JSON.parse(m.data);
  if (d.id && pending.has(d.id)) { pending.get(d.id)(d.result ?? d.error); pending.delete(d.id); }
  else if (d.method === "Runtime.consoleAPICalled") logs.push(d.params.type + ": " + d.params.args.map((a) => a.value ?? a.description).join(" "));
  else if (d.method === "Runtime.exceptionThrown") logs.push("EXC: " + (d.params.exceptionDetails.exception?.description ?? d.params.exceptionDetails.text));
};
await new Promise((r) => (ws.onopen = r));
await send("Runtime.enable");
if (process.env.RELOAD) {
  // RELOAD=1：先刷新页面再取控制台报错（页面加载期的错误只有这样才抓得到）
  await send("Page.enable");
  await send("Page.reload", { ignoreCache: true });
  await new Promise((r) => setTimeout(r, Number(process.env.RELOAD) * 1000 || 8000));
}
await new Promise((r) => setTimeout(r, 500));
const r = await send("Runtime.evaluate", { expression: expr, returnByValue: true, awaitPromise: true });
console.log("result:", JSON.stringify(r.result?.value ?? r, null, 1));
if (process.env.SHOT) {
  // SHOT=路径.png：直接截页面内容（不依赖窗口在前台，不打扰正在用电脑的人）
  const s = await send("Page.captureScreenshot", { format: "png" });
  (await import("node:fs")).writeFileSync(process.env.SHOT, Buffer.from(s.data, "base64"));
  console.log("截图:", process.env.SHOT);
}
if (logs.length) console.log("console:\n" + logs.slice(-20).join("\n"));
ws.close();
