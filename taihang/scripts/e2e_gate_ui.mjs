/**
 * 付费闸门的浏览器端到端验收（太行二开 M2）：真实 Edge（无头）+ 真实后端 + 假上游，走一遍用户会走的路。
 *
 * 先起环境：   pwsh -File taihang\scripts\smoke_gate_up.ps1 -Nuxt
 * 再跑本脚本： node taihang\scripts\e2e_gate_ui.mjs            （截图在 <smoke>\shots\，退出码非 0 = 有断言失败）
 * 用完拆掉：   pwsh -File taihang\scripts\smoke_gate_down.ps1
 *
 * 验收口径是**假上游被提交了几次**（GET /_stats），不是界面上显示了什么：
 *   1 点「生成」        → 节点出现「等待批准」+ 预计 ¥0.06（按次 × 6 分），徽标 1 个待批准，上游提交 0 次
 *   2 打开审批、批准     → 上游恰好提交 1 次，节点走到「已完成」并出现视频，徽标消失
 *   3 同内容再抽        → 审批卡提示「之前已成功生成过」；驳回 → 节点「已取消」，上游仍是 1 次
 *   4 刷新页面          → 等待批准的节点仍在（重新接上跟踪），从徽标列表批准 → 节点自己更新，上游 2 次
 *   5 另一个节点同内容   → 受理被拦（409/40990），界面提示并直接打开已有任务的审批
 */
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { Cdp, killEdge, launchEdge, sleep } from "./cdp.mjs";

const SMOKE_ROOT = process.env.SMOKE_ROOT ?? "D:\\tabtv\\tmp\\smoke";
const smoke = JSON.parse(readFileSync(join(SMOKE_ROOT, "smoke.json"), "utf8"));
const SHOTS = join(SMOKE_ROOT, "shots");
const PROMPT = "四条狗站在老卫生室门口，镜头缓慢推近，不要字幕";

const results = [];
function check(name, ok, detail = "") {
  results.push({ name, ok: Boolean(ok), detail });
  console.log(`${ok ? "✔" : "✖"} ${name}${detail ? `  —— ${detail}` : ""}`);
}

async function api(method, path, body) {
  const res = await fetch(`${smoke.api}/api/v1${path}`, {
    method, headers: { "Content-Type": "application/json" }, body: body === undefined ? undefined : JSON.stringify(body)
  });
  const text = await res.text();
  return { status: res.status, json: text ? JSON.parse(text) : {} };
}
const rawSubmits = async () => (await (await fetch(smoke.statsUrl)).json()).submits;
let submitsBase = 0; // 假上游的计数器跨次运行不清零，断言一律相对本次开始时的读数
const submits = async () => (await rawSubmits()) - submitsBase;

const node = (id, x) => ({
  id, type: "video", title: id === "n_video_1" ? "太行犬开口" : "太行犬开口（副本）", position: { x, y: 120 }, size: { w: 330, h: 180 },
  params: { model: "gate_video", prompt: PROMPT, aspect_ratio: "9:16", duration: 5 }
});

/** 画布复位成两个干净的视频节点，并清掉上一次留下的待批准任务（否则同内容唯一索引会拦住第一次生成）。 */
async function resetWorld() {
  const pending = await api("GET", "/gate/pending");
  for (const item of pending.json.items ?? []) await api("POST", `/generations/${item.generationId}/reject`, { note: "e2e 复位" });
  const project = (await api("GET", `/projects/${smoke.projectId}`)).json;
  const version = project.canvasVersion ?? project.version ?? 0;
  const saved = await api("PUT", `/projects/${smoke.projectId}/canvas`, {
    version,
    canvasData: { schemaVersion: 1, viewport: { x: 0, y: 0, zoom: 1 }, edges: [], nodes: [node("n_video_1", 120), node("n_video_2", 620)] }
  });
  if (saved.status >= 300) throw new Error(`复位画布失败：HTTP ${saved.status} ${JSON.stringify(saved.json)}`);
}

/** 画布节点头部状态（「等待批准」「生成中」「已完成」…）。 */
const nodeStatus = (cdp, id) => cdp.eval(`(document.querySelector('.vue-flow__node[data-id="${id}"] .node-heading small') || {}).innerText ?? ''`);

async function selectNode(cdp, id) {
  await cdp.click(`.vue-flow__node[data-id="${id}"] .node-heading`);
  await cdp.waitFor(`!!document.querySelector('.vue-flow__node[data-id="${id}"] .node-param-panel')`, { what: `${id} 的参数面板` });
}

async function clickGenerate(cdp, id) {
  const ready = `(() => { const b = document.querySelector('.vue-flow__node[data-id="${id}"] .node-generate'); return !!b && !b.disabled; })()`;
  try {
    await cdp.waitFor(ready, { timeout: 30_000, what: "生成按钮可点" });
  } catch (error) {
    const hint = await cdp.eval(`(document.querySelector('.vue-flow__node[data-id="${id}"] .node-generate') || {}).title ?? '(没有按钮)'`);
    throw new Error(`${error.message}；按钮提示：${hint}`);
  }
  await cdp.click(`.vue-flow__node[data-id="${id}"] .node-generate`);
}

async function openCanvas(cdp) {
  await cdp.navigate(smoke.canvasUrl);
  try {
    await cdp.waitFor(`!!document.querySelector('.vue-flow__node[data-id="n_video_1"]')`, { timeout: 90_000, what: "画布节点出现" });
  } catch {
    // 开发服务器首次优化依赖会让页面重载一次
    await cdp.navigate(smoke.canvasUrl);
    await cdp.waitFor(`!!document.querySelector('.vue-flow__node[data-id="n_video_1"]')`, { timeout: 90_000, what: "画布节点出现（重试）" });
  }
}

// 先等过渡动画走完（对话框淡入约 0.3 秒）：第一次实测时截到半透明的中间帧，差点当成样式 bug。
const shot = async (cdp, name) => { await sleep(800); return cdp.screenshot(join(SHOTS, `${name}.jpg`)); };

async function main() {
  await resetWorld();
  submitsBase = await rawSubmits();
  // 视口要够高：视频节点出结果后会长高，参数面板（含「生成」按钮）被挤到下面，视口外的按钮点不到。
  const edge = await launchEdge({ port: 9333, width: 1440, height: 1400 });
  const cdp = await Cdp.attach(9333);
  await cdp.init();
  try {
    // ① 点生成 → 等待批准 ----------------------------------------------------------------------------
    await openCanvas(cdp);
    await selectNode(cdp, "n_video_1");
    await clickGenerate(cdp, "n_video_1");
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-node-overlay"]')`, { what: "节点上出现「等待批准」" });
    const overlay = await cdp.text('[data-testid="gate-node-overlay"]');
    check("① 节点显示「等待批准」", /等待批准/.test(overlay), overlay.replace(/\s+/g, " "));
    await cdp.waitFor(`/预计 ¥/.test((document.querySelector('[data-testid="gate-node-overlay"]') || {}).innerText || '')`, { what: "遮罩显示预计金额" });
    // 种子模型走平台默认价（按次），单价 6 分 → 1 次 × 6 分 = ¥0.06；按秒计价的算式在后端单测里覆盖。
    check("① 预计花费 ¥0.06（按次 × 6 分）", /预计 ¥0\.06/.test(await cdp.text('[data-testid="gate-node-overlay"]')));
    check("① 节点头部状态是「等待批准」", (await nodeStatus(cdp, "n_video_1")) === "等待批准", await nodeStatus(cdp, "n_video_1"));
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-badge-pill"]')`, { what: "全站徽标出现" });
    check("① 徽标显示 1 个待批准", /1 个任务待批准/.test(await cdp.text('[data-testid="gate-badge-pill"]')), await cdp.text('[data-testid="gate-badge-pill"]'));
    const disabled = await cdp.eval(`document.querySelector('.vue-flow__node[data-id="n_video_1"] .node-generate').disabled`);
    check("① 等待批准期间「生成」按钮不可点", disabled === true);
    await sleep(4000); // 给执行器留出「本该动手」的时间
    check("① 批准前上游一次没碰", (await submits()) === 0, `上游提交次数 ${await submits()}`);
    await shot(cdp, "01-awaiting");

    // ② 批准 -------------------------------------------------------------------------------------------
    await cdp.click('[data-testid="gate-node-review"]');
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-dialog"]')`, { what: "审批对话框" });
    await cdp.waitFor(`/老卫生室/.test((document.querySelector('[data-testid="gate-prompt"]') || {}).innerText || '')`, { what: "对话框显示真正会发给上游的提示词" });
    check("② 对话框展示提示词全文", true);
    check("② 对话框显示预计花费 ¥0.06", (await cdp.text('[data-testid="gate-est"]')) === "¥0.06", await cdp.text('[data-testid="gate-est"]'));
    // M2b：审批卡不只给总价 —— 几秒、几条、画幅，以及总价怎么算的（节点参数：时长 5、画幅 9:16，清晰度 720p 是参数面板的默认值；按次计价 6 分）。
    const specText = await cdp.text('[data-testid="gate-spec"]');
    check("② 对话框显示规格：5 秒 · 1 条 · 9:16 · 720p", specText === "5 秒 · 1 条 · 9:16 · 720p", specText ?? "(没有规格这一行)");
    const formula = await cdp.text('[data-testid="gate-formula"]');
    check("② 对话框显示计价算式：1 次 × ¥0.06 / 次 = ¥0.06", formula === "计价：1 次 × ¥0.06 / 次 = ¥0.06", formula ?? "(没有算式这一行)");
    const budget = await cdp.text('[data-testid="gate-budget"]');
    check("② 今日预算一栏是「已批准 ¥x / 不限」，不会出现「未设单价」", /^已批准 ¥\d+\.\d{2} \/ 不限$/.test(budget ?? ""), budget ?? "(没有这一栏)");
    // 详情还在加载时「批准」是禁用的（对话框不让人盲批）；提示词与预算已经显示出来并不代表详情加载完了，
    // 所以这里要等它变成可点，而不是瞬时读一次——第一版瞬时读，在全新的 nuxt dev 上偶发读到「正在加载」而红。
    await cdp.waitFor(`(() => { const b = document.querySelector('[data-testid="gate-approve"]'); return !!b && !b.disabled; })()`, { what: "详情加载完后「批准」可点" });
    check("② 没有放行项时「批准」可点", true);
    await shot(cdp, "02-dialog");
    await cdp.click('[data-testid="gate-approve"]');
    await cdp.waitFor(`!document.querySelector('[data-testid="gate-dialog"]')`, { what: "批准后对话框关闭" });
    await cdp.waitFor(`!document.querySelector('[data-testid="gate-node-overlay"]')`, { what: "批准后节点遮罩消失" });
    check("② 批准后节点离开「等待批准」", true, await nodeStatus(cdp, "n_video_1"));
    await cdp.waitFor(`/已完成/.test((document.querySelector('.vue-flow__node[data-id="n_video_1"] .node-heading small') || {}).innerText || '')`, { timeout: 180_000, what: "节点走到「已完成」" });
    check("② 节点走到「已完成」", true);
    check("② 批准后上游恰好提交 1 次", (await submits()) === 1, `上游提交次数 ${await submits()}`);
    await cdp.waitFor(`!!document.querySelector('.vue-flow__node[data-id="n_video_1"] video')`, { timeout: 30_000, what: "节点上出现视频" });
    check("② 节点上出现了视频", true);
    await cdp.waitFor(`!document.querySelector('[data-testid="gate-badge"]')`, { what: "徽标消失" });
    check("② 没有待批准任务时徽标消失", true);
    await shot(cdp, "03-approved-done");

    // ③ 同内容再抽 → 提示已成功过 → 驳回 -----------------------------------------------------------------
    await selectNode(cdp, "n_video_1");
    await clickGenerate(cdp, "n_video_1");
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-node-overlay"]')`, { what: "再抽后又在等待批准" });
    await cdp.click('[data-testid="gate-node-review"]');
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-prev-success"]')`, { what: "审批卡提示之前成功过" });
    check("③ 同内容已成功过：审批卡提示重复花钱", true, (await cdp.text('[data-testid="gate-prev-success"]')).replace(/\s+/g, " "));
    await shot(cdp, "04-dialog-prev-success");
    await cdp.click('[data-testid="gate-reject"]');
    await cdp.waitFor(`!document.querySelector('[data-testid="gate-dialog"]')`, { what: "驳回后对话框关闭" });
    await cdp.waitFor(`/已取消/.test((document.querySelector('.vue-flow__node[data-id="n_video_1"] .node-heading small') || {}).innerText || '')`, { what: "节点显示已取消" });
    check("③ 驳回后节点显示「已取消」", true);
    await sleep(3000);
    check("③ 驳回不会再提交上游", (await submits()) === 1, `上游提交次数 ${await submits()}`);

    // ③' 节点遮罩上的「取消」按钮，不进对话框
    await selectNode(cdp, "n_video_1");
    await clickGenerate(cdp, "n_video_1");
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-node-cancel"]')`, { what: "遮罩上的取消按钮" });
    await cdp.click('[data-testid="gate-node-cancel"]');
    await cdp.waitFor(`!document.querySelector('[data-testid="gate-node-overlay"]')`, { what: "点取消后遮罩消失" });
    await cdp.waitFor(`/已取消/.test((document.querySelector('.vue-flow__node[data-id="n_video_1"] .node-heading small') || {}).innerText || '')`, { what: "节点显示已取消" });
    check("③ 节点遮罩上直接点「取消」：节点「已取消」，上游仍是 1 次", (await submits()) === 1, `上游提交次数 ${await submits()}`);
    await cdp.waitFor(`!document.querySelector('[data-testid="gate-badge"]')`, { what: "取消后徽标消失" });

    // ④ 刷新页面后仍在，从徽标列表批准 --------------------------------------------------------------------
    await selectNode(cdp, "n_video_1");
    await clickGenerate(cdp, "n_video_1");
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-node-overlay"]')`, { what: "第三次受理后在等待批准" });
    // 等画布自动保存（防抖 700ms）把**这一个**任务的「等待批准」存进去，再刷新。
    // ⚠️ 只看状态不够：上一轮留下的存盘也可能是 awaiting_approval，第一次写这个脚本时就这样空过了一回，
    //    然后刷新抢在自动保存之前，节点回到上一个任务的「已取消」—— 必须比对任务号。
    const expectedId = ((await api("GET", "/gate/pending")).json.items ?? [])[0]?.generationId;
    const deadline = Date.now() + 20_000;
    let stored = "";
    while (Date.now() < deadline) {
      const result = ((await api("GET", `/projects/${smoke.projectId}`)).json.canvasData?.nodes ?? [])
        .find(item => item.id === "n_video_1")?.result;
      stored = `${result?.id ?? ""}/${result?.status ?? ""}`;
      if (expectedId && stored === `${expectedId}/awaiting_approval`) break;
      await sleep(300);
    }
    check("④ 画布已把这个任务的「等待批准」存盘", Boolean(expectedId) && stored === `${expectedId}/awaiting_approval`, `存盘 ${stored}，待批准任务 ${expectedId}`);
    await openCanvas(cdp);
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-node-overlay"]')`, { what: "刷新后节点仍显示等待批准" });
    check("④ 刷新页面后节点仍在「等待批准」", true);
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-badge-pill"]')`, { what: "刷新后徽标出现" });
    await cdp.click('[data-testid="gate-badge-pill"]');
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-badge-panel"]')`, { what: "徽标列表展开" });
    const badgeSpec = await cdp.text('[data-testid="gate-badge-spec"]');
    check("④ 待批准列表的每一行也带规格：5 秒 · 1 条 · 9:16 · 720p", badgeSpec === "5 秒 · 1 条 · 9:16 · 720p", badgeSpec ?? "(没有规格)");
    await shot(cdp, "05-badge-panel");
    await cdp.click('[data-testid="gate-badge-review"]');
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-dialog"]')`, { what: "从列表打开审批" });
    await cdp.click('[data-testid="gate-approve"]');
    await cdp.waitFor(`!document.querySelector('[data-testid="gate-dialog"]')`, { what: "批准后对话框关闭" });
    await cdp.waitFor(`/已完成/.test((document.querySelector('.vue-flow__node[data-id="n_video_1"] .node-heading small') || {}).innerText || '')`, { timeout: 180_000, what: "节点自己走到已完成" });
    check("④ 从列表批准后，画布上的节点自己更新到「已完成」", true);
    check("④ 上游共提交 2 次", (await submits()) === 2, `上游提交次数 ${await submits()}`);

    // ⑤ 另一个节点同内容：被拦，直接打开已有任务的审批 -----------------------------------------------------
    await selectNode(cdp, "n_video_1");
    await clickGenerate(cdp, "n_video_1");
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-node-overlay"]')`, { what: "节点 1 再次等待批准" });
    await selectNode(cdp, "n_video_2");
    await clickGenerate(cdp, "n_video_2");
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-dialog"]')`, { what: "被拦后直接打开已有任务的审批" });
    check("⑤ 同内容撞车：提示并直接打开已有任务的审批", true);
    const toast = await cdp.eval(`[...document.querySelectorAll('.el-message')].map(item => item.innerText).join(' | ')`);
    check("⑤ 提示文案不是「生成失败」", /不会重复提交/.test(toast) && !/生成失败/.test(toast), toast);
    check("⑤ 节点 2 没有被当成失败", !/生成失败|失败/.test(await nodeStatus(cdp, "n_video_2")), `节点 2 状态：${await nodeStatus(cdp, "n_video_2") || "(无)"}`);
    await shot(cdp, "06-duplicate-live");
    await cdp.click('[data-testid="gate-reject"]');
    await cdp.waitFor(`!document.querySelector('[data-testid="gate-dialog"]')`, { what: "收尾：驳回" });

    // ⑥ 页面里不能有意外的错误 -----------------------------------------------------------------------------
    const allowed = [/HTTP 409 .*\/api\/v1\/generations$/]; // ⑤ 里故意撞出来的 40990
    const unexpected = cdp.problems.filter(line => !allowed.some(re => re.test(line)));
    check("⑥ 浏览器里没有意外的控制台错误 / 未捕获异常 / 接口失败", unexpected.length === 0, unexpected.slice(0, 5).join(" ¦ "));
  } catch (error) {
    check("脚本中断", false, error.message);
    await shot(cdp, "99-failure").catch(() => undefined);
  } finally {
    cdp.close();
    await killEdge(edge);
  }

  const failed = results.filter(item => !item.ok);
  console.log(`\n${results.length - failed.length}/${results.length} 通过；截图：${SHOTS}`);
  process.exit(failed.length === 0 ? 0 : 1);
}

await main();
