/**
 * 极简 Chrome DevTools Protocol 客户端 + 无头 Edge 启动器（Node 24 自带 WebSocket / fetch，零依赖）。
 *
 * 为什么不用 Playwright：这台机器没装，也不想为了验收脚本往 frontend 里加一个几百 MB 的依赖。
 * 为什么不用 Cursor 内置浏览器：它在后台自动化时窗口是隐藏的，截不了图、拿不到可访问性树。
 *
 * 只给太行二开的浏览器验收脚本用（taihang/scripts/e2e_*.mjs）。
 */
import { spawn } from "node:child_process";
import { mkdirSync, writeFileSync } from "node:fs";
import { dirname } from "node:path";

const EDGE = "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe";

export const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

/** 启动无头 Edge，等调试端口就绪，返回进程句柄。 */
export async function launchEdge({ port = 9333, profileDir = "D:\\tabtv\\tmp\\edge_profile", width = 1440, height = 900, exe = EDGE } = {}) {
  const child = spawn(exe, [
    "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
    `--remote-debugging-port=${port}`, `--user-data-dir=${profileDir}`, `--window-size=${width},${height}`,
    "--disable-background-timer-throttling", "--disable-renderer-backgrounding", "--disable-backgrounding-occluded-windows",
    // 窗口被别的窗口（比如 IDE）盖住时，Chrome 会当成「不可见」：不出帧、CSS 过渡停在半路、visibilityState 变 hidden，
    // 抽屉 / 对话框的关闭动画永远不结束 —— 验收脚本会莫名其妙超时（M4 浏览器验收里碰到过）。关掉遮挡检测。
    "--disable-features=CalculateNativeWinOcclusion", "about:blank"
  ], { stdio: "ignore", windowsHide: true });
  child.unref();
  const deadline = Date.now() + 30_000;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`http://127.0.0.1:${port}/json/version`);
      if (res.ok) return child;
    } catch { /* 还没起来 */ }
    await sleep(300);
  }
  child.kill();
  throw new Error("Edge 调试端口 30 秒内没有就绪");
}

export class Cdp {
  static async attach(port = 9333) {
    const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
    const page = targets.find(item => item.type === "page");
    if (!page) throw new Error("没有可用的页面目标");
    const ws = new WebSocket(page.webSocketDebuggerUrl);
    await new Promise((resolve, reject) => { ws.onopen = resolve; ws.onerror = () => reject(new Error("连不上 CDP WebSocket")); });
    return new Cdp(ws, port);
  }

  constructor(ws, port) {
    this.ws = ws;
    this.port = port;
    this.seq = 0;
    this.pending = new Map();
    this.handlers = [];
    /** 页面里的错误：控制台 error、未捕获异常、失败的请求（4xx/5xx 的 API）。 */
    this.problems = [];
    ws.onmessage = (event) => {
      const message = JSON.parse(event.data);
      if (message.id && this.pending.has(message.id)) {
        const { resolve, reject } = this.pending.get(message.id);
        this.pending.delete(message.id);
        if (message.error) reject(new Error(`${message.error.message}`)); else resolve(message.result);
        return;
      }
      for (const handler of this.handlers) handler(message);
    };
    this.on((message) => {
      if (message.method === "Runtime.exceptionThrown") {
        this.problems.push(`未捕获异常：${message.params.exceptionDetails?.exception?.description ?? message.params.exceptionDetails?.text}`);
      } else if (message.method === "Runtime.consoleAPICalled" && message.params.type === "error") {
        this.problems.push(`console.error：${message.params.args.map(arg => arg.value ?? arg.description ?? "").join(" ").slice(0, 300)}`);
      } else if (message.method === "Network.responseReceived") {
        const { response } = message.params;
        if (response.status >= 400 && /\/api\//.test(response.url)) this.problems.push(`HTTP ${response.status} ${response.url}`);
      }
    });
  }

  on(handler) { this.handlers.push(handler); }

  send(method, params = {}) {
    const id = ++this.seq;
    this.ws.send(JSON.stringify({ id, method, params }));
    return new Promise((resolve, reject) => this.pending.set(id, { resolve, reject }));
  }

  async init() {
    await Promise.all([this.send("Page.enable"), this.send("Runtime.enable"), this.send("Network.enable"), this.send("DOM.enable")]);
  }

  /** 在页面里求值（支持 Promise），返回值按值取回；页面抛错则这里抛错。 */
  async eval(expression) {
    const result = await this.send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (result.exceptionDetails) throw new Error(`页面脚本出错：${result.exceptionDetails.exception?.description ?? result.exceptionDetails.text}`);
    return result.result.value;
  }

  async navigate(url) {
    const loaded = new Promise((resolve) => {
      const handler = (message) => { if (message.method === "Page.loadEventFired") { this.handlers = this.handlers.filter(h => h !== handler); resolve(); } };
      this.on(handler);
    });
    await this.send("Page.navigate", { url });
    await Promise.race([loaded, sleep(60_000)]);
  }

  /** 等表达式为真（脚本内部的阻塞等待，不是对话里的轮询）。 */
  async waitFor(expression, { timeout = 30_000, interval = 250, what = expression } = {}) {
    const deadline = Date.now() + timeout;
    let last;
    while (Date.now() < deadline) {
      try { last = await this.eval(expression); if (last) return last; } catch (error) { last = error.message; }
      await sleep(interval);
    }
    throw new Error(`等待超时（${timeout / 1000}s）：${what}`);
  }

  /** 元素中心点（视口坐标）；找不到或不可见返回 null。 */
  async center(selector, { text } = {}) {
    return await this.eval(`(() => {
      const list = [...document.querySelectorAll(${JSON.stringify(selector)})];
      const el = list.find(item => ${text ? `item.textContent.includes(${JSON.stringify(text)})` : "true"});
      if (!el) return null;
      el.scrollIntoView({ block: "center", inline: "center" });
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0) return null;
      const x = r.left + r.width / 2, y = r.top + r.height / 2;
      return { x, y, inViewport: x >= 0 && y >= 0 && x <= innerWidth && y <= innerHeight, viewport: innerWidth + "x" + innerHeight };
    })()`);
  }

  /** 真实鼠标点击（先移动再按下抬起），Vue Flow 选节点这类依赖指针事件的交互也能触发。 */
  async click(selector, options = {}) {
    await this.waitFor(`!!(${this.centerExpr(selector, options)})`, { what: `可点击的 ${selector}${options.text ? `「${options.text}」` : ""}`, timeout: options.timeout ?? 15_000 });
    const point = await this.center(selector, options);
    if (!point) throw new Error(`找不到可点击的 ${selector}`);
    // 画布是被拖拽平移的，不是页面滚动：scrollIntoView 拉不回视口外的元素，点出去的坐标会静默落空。
    if (!point.inViewport) throw new Error(`${selector} 在视口之外（中心 ${Math.round(point.x)},${Math.round(point.y)}，视口 ${point.viewport}），点不到`);
    await this.send("Input.dispatchMouseEvent", { type: "mouseMoved", x: point.x, y: point.y });
    await this.send("Input.dispatchMouseEvent", { type: "mousePressed", x: point.x, y: point.y, button: "left", clickCount: 1 });
    await this.send("Input.dispatchMouseEvent", { type: "mouseReleased", x: point.x, y: point.y, button: "left", clickCount: 1 });
  }

  centerExpr(selector, { text } = {}) {
    return `(() => { const el = [...document.querySelectorAll(${JSON.stringify(selector)})].find(item => ${text ? `item.textContent.includes(${JSON.stringify(text)})` : "true"}); if (!el) return false; const r = el.getBoundingClientRect(); return r.width > 0 && r.height > 0; })()`;
  }

  async text(selector) {
    return await this.eval(`(document.querySelector(${JSON.stringify(selector)}) || {}).innerText ?? null`);
  }

  async exists(selector) {
    return await this.eval(`!!document.querySelector(${JSON.stringify(selector)})`);
  }

  /** 截图成 JPEG（≤1600 宽，便于直接在对话里预览）。 */
  async screenshot(path) {
    const shot = await this.send("Page.captureScreenshot", { format: "jpeg", quality: 82 });
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, Buffer.from(shot.data, "base64"));
    return path;
  }

  close() { this.ws.close(); }
}

/** 关掉指定端口的 Edge（按调试端口反查进程，连同子进程）。 */
export async function killEdge(child) {
  if (!child?.pid) return;
  await new Promise(resolve => spawn("taskkill", ["/PID", String(child.pid), "/T", "/F"], { stdio: "ignore" }).on("exit", resolve));
}
