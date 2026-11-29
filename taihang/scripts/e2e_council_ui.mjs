/**
 * 评审会的浏览器端到端验收（太行二开 M4）：真实 Edge（无头）+ 真实后端 + 假上游（视频 + 评审会发言），走一遍用户会走的路。
 *
 * 先起环境：   pwsh -File taihang\scripts\smoke_gate_up.ps1 -Nuxt -FreshData
 * 再跑本脚本： node taihang\scripts\e2e_council_ui.mjs          （截图在 <smoke>\shots\，退出码非 0 = 有断言失败）
 * 用完拆掉：   pwsh -File taihang\scripts\smoke_gate_down.ps1
 *
 * 画布是脚本自己写进去的三个节点 + 一条连线：评审会文本节点 → 视频节点（带一句评审之后追加的话），
 * 另有一个「发言模型写错」的评审会节点。验收口径是**界面上人看到的东西**，与假上游被调用的次数对一下：
 *   1 点「生成」评审会节点 → 节点角标冒出来，说「评审中」，点它开抽屉，抽屉在会没开完时打开、之后自己更新成「评审通过 · 2 轮」
 *   2 抽屉内容            → 两轮、四位评审的意见、修改员的新稿、定稿原文；上游发言 4 次评审 + 1 次修改员（没有多开）
 *   3 视频节点点「生成」   → 审批卡写明评审会结论，评审之后追加的那句话黄底高亮，并说明有几个字没评审；
 *                           点「查看评审过程」在审批卡上方打开同一场会的抽屉
 *   4 评审会没开成         → 节点失败层写出真实原因（不是笼统的「生成失败」），没开过的会不给「查看评审过程」
 *   5 轮数用完没通过的会   → （用接口造一场只开 1 轮的会 + 一条用它的定稿的视频，策略要求评审）审批卡写「未通过」、整段评审过、
 *                           要放行「评审会」才能批；抽屉写明「没有通过评审」「最后一版之后没有再评审」
 *   6 没评审过的视频       → 策略要求评审时，审批卡写「还没有评审结论」、不涂黄、不写图例，同样要放行「评审会」才能批
 */
import { readFileSync, rmSync } from "node:fs";
import { join } from "node:path";
import { Cdp, killEdge, launchEdge, sleep } from "./cdp.mjs";

const SMOKE_ROOT = process.env.SMOKE_ROOT ?? "D:\\tabtv\\tmp\\smoke";
const smoke = JSON.parse(readFileSync(join(SMOKE_ROOT, "smoke.json"), "utf8"));
const SHOTS = join(SMOKE_ROOT, "shots");

// 与 cmd/fakeupstream/chat.go、desktop/council_e2e_test.go 的剧本同源
const DRAFT = "黑狗站在院子里，镜头缓慢推近。";
const FINAL = "【修改稿】无字幕。黑狗四脚着地站在地面，镜头缓慢推近。再次声明：无字幕。";
const EXTRA = "竖屏特写，电影感"; // 评审之后追加的话（8 个字）
const DRAFT_B = "另一稿：白狗蹲在门槛上，镜头缓慢拉远。"; // 假上游认「另一稿」，改出另一份定稿
const FINAL_B = "【修改稿】无字幕。白狗四脚着地站在地面，镜头缓慢拉远。再次声明：无字幕。";
const PLAIN = "四条狗站在老卫生室门口，镜头缓慢推近，不要字幕"; // 没经过评审会的提示词
const BAD_MODEL = "不存在的模型";

// 节点号每次运行都换新的：画布打开时会把「这个节点号最近一次的生成」接回节点（上次开过会的节点一打开就是「已完成」），
// 复用节点号就分不清角标是这次的还是上次留下的 —— 第一次重跑时「评审中」就是这样等不到的。
const RUN = Date.now().toString(36);
const ID = { council: `n_council_${RUN}`, video: `n_video_c_${RUN}`, bad: `n_council_bad_${RUN}` };

const results = [];
function check(name, ok, detail = "") {
  results.push({ name, ok: Boolean(ok), detail });
  console.log(`${ok ? "✔" : "✖"} ${name}${detail ? `  —— ${detail}` : ""}`);
}

async function api(method, path, body, headers = {}) {
  const res = await fetch(`${smoke.api}/api/v1${path}`, {
    method, headers: { "Content-Type": "application/json", ...headers }, body: body === undefined ? undefined : JSON.stringify(body)
  });
  const text = await res.text();
  return { status: res.status, json: text ? JSON.parse(text) : {} };
}
const stats = async () => (await (await fetch(smoke.statsUrl)).json());
let base = { critics: 0, revisers: 0, submits: 0 }; // 假上游的计数器跨次运行不清零，断言一律相对本次开始时的读数
const delta = async () => {
  const now = await stats();
  return { critics: now.critics - base.critics, revisers: now.revisers - base.revisers, submits: now.submits - base.submits };
};

const councilNode = { id: ID.council, type: "text", title: "评审会", position: { x: 80, y: 80 }, size: { w: 340, h: 240 }, params: { model: "taihang_council", prompt: DRAFT } };
const videoNode = {
  id: ID.video, type: "video", title: "评审后的视频", position: { x: 560, y: 80 }, size: { w: 330, h: 180 },
  params: { model: "gate_video", prompt: EXTRA, aspect_ratio: "9:16", duration: 5 }
};
const badNode = { id: ID.bad, type: "text", title: "评审会（模型写错）", position: { x: 80, y: 520 }, size: { w: 340, h: 240 }, params: { model: "taihang_council", prompt: DRAFT } };

/** 视频模型的闸门策略（单价固定 6 分；是否要求视频提示词过评审会由调用方定）。 */
const setPolicy = extra => api("PUT", "/gate/policies/gate_video", { approve: null, fenPerUnit: 6, ...extra });

let keySeq = 0;
/** 不经画布，直接用接口受理一个任务，返回任务号（用来造「只开 1 轮的会」与「没评审过的视频」）。 */
async function acceptDirect(fields) {
  const res = await api("POST", "/generations", { projectId: smoke.projectId, count: 1, params: {}, inputs: [], ...fields },
    { "Idempotency-Key": `e2e-council-${RUN}-${++keySeq}` });
  if (res.status >= 300) throw new Error(`接口受理失败：HTTP ${res.status} ${JSON.stringify(res.json)}`);
  return res.json.id;
}

/** 等一场会开完（不再是进行中），返回评审记录。 */
async function waitCouncilSettled(generationId) {
  const deadline = Date.now() + 60_000;
  while (Date.now() < deadline) {
    const res = await api("GET", `/generations/${generationId}/council`);
    if (res.status === 200 && res.json.status !== "running") return res.json;
    await sleep(500);
  }
  throw new Error(`任务 ${generationId} 的评审会 60 秒没有开完`);
}

/** 画布复位成脚本要的样子，清掉上一次留下的待批准任务，发言模型与闸门策略也复位。 */
async function resetWorld() {
  const pending = await api("GET", "/gate/pending");
  for (const item of pending.json.items ?? []) await api("POST", `/generations/${item.generationId}/reject`, { note: "e2e 复位" });
  const set = await api("PUT", "/settings", { "council.model": "council_chat", "council.rounds": 3 });
  if (set.status >= 300) throw new Error(`复位发言模型失败：HTTP ${set.status} ${JSON.stringify(set.json)}`);
  const policy = await setPolicy({ requireCouncil: false });
  if (policy.status >= 300) throw new Error(`复位闸门策略失败：HTTP ${policy.status} ${JSON.stringify(policy.json)}`);
  const project = (await api("GET", `/projects/${smoke.projectId}`)).json;
  const version = project.canvasVersion ?? project.version ?? 0;
  const saved = await api("PUT", `/projects/${smoke.projectId}/canvas`, {
    version,
    canvasData: {
      schemaVersion: 1, viewport: { x: 0, y: 0, zoom: 1 },
      edges: [{ id: "e_council_video", source: ID.council, sourceHandle: "out", target: ID.video, targetHandle: "in", order: 1 }],
      nodes: [councilNode, videoNode, badNode]
    }
  });
  if (saved.status >= 300) throw new Error(`复位画布失败：HTTP ${saved.status} ${JSON.stringify(saved.json)}`);
}

const nodeSel = id => `.vue-flow__node[data-id="${id}"]`;
const nodeStatus = (cdp, id) => cdp.eval(`(document.querySelector('${nodeSel(id)} .node-heading small') || {}).innerText ?? ''`);

async function selectNode(cdp, id) {
  // 点之前先看这个点上到底是不是这个节点：被别的元素盖住时，真实鼠标点出去的是别的东西（第一次跑时点中了右上角的「设置」，整页跳走了）。
  await cdp.waitFor(`!!document.querySelector('${nodeSel(id)} .node-heading')`, { what: `${id} 的标题` });
  const point = await cdp.center(`${nodeSel(id)} .node-heading`);
  const hit = point && await cdp.eval(`(() => { const el = document.elementFromPoint(${point.x}, ${point.y}); return el ? (el.closest('.vue-flow__node')?.dataset.id ?? (el.tagName + '.' + el.className)) : null; })()`);
  if (!point || hit !== id) throw new Error(`${id} 的标题点不到：中心 (${Math.round(point?.x ?? -1)},${Math.round(point?.y ?? -1)}) 处是 ${hit}`);
  await cdp.click(`${nodeSel(id)} .node-heading`);
  await cdp.waitFor(`!!document.querySelector('${nodeSel(id)} .node-param-panel')`, { what: `${id} 的参数面板` });
}

async function clickGenerate(cdp, id) {
  const ready = `(() => { const b = document.querySelector('${nodeSel(id)} .node-generate'); return !!b && !b.disabled; })()`;
  try {
    await cdp.waitFor(ready, { timeout: 30_000, what: "生成按钮可点" });
  } catch (error) {
    const hint = await cdp.eval(`(document.querySelector('${nodeSel(id)} .node-generate') || {}).title ?? '(没有按钮)'`);
    throw new Error(`${error.message}；按钮提示：${hint}`);
  }
  await cdp.click(`${nodeSel(id)} .node-generate`);
}

async function openCanvas(cdp) {
  await cdp.navigate(smoke.canvasUrl);
  try {
    await cdp.waitFor(`!!document.querySelector('${nodeSel(ID.council)}')`, { timeout: 90_000, what: "画布节点出现" });
  } catch {
    await cdp.navigate(smoke.canvasUrl); // 开发服务器首次优化依赖会让页面重载一次
    await cdp.waitFor(`!!document.querySelector('${nodeSel(ID.council)}')`, { timeout: 90_000, what: "画布节点出现（重试）" });
  }
}

/** 重新载入画布（待批准列表是定时 + 回到页面时才刷新，用接口造出来的任务要靠重载才看得见），从徽标列表打开唯一一个待批准任务的审批卡。 */
async function openPendingReview(cdp) {
  await openCanvas(cdp);
  await cdp.waitFor(`!!document.querySelector('[data-testid="gate-badge-pill"]')`, { what: "徽标出现" });
  await cdp.click('[data-testid="gate-badge-pill"]');
  await cdp.waitFor(`!!document.querySelector('[data-testid="gate-badge-panel"]')`, { what: "徽标列表展开" });
  await cdp.click('[data-testid="gate-badge-review"]');
  await cdp.waitFor(`!!document.querySelector('[data-testid="gate-dialog"]')`, { what: "审批对话框" });
  await cdp.waitFor(`/\\S/.test((document.querySelector('[data-testid="gate-prompt"]') || {}).innerText || '')`, { what: "审批卡显示提示词" });
}

// 先等过渡动画走完（抽屉 / 对话框淡入约 0.3 秒）：避免截到半透明的中间帧。
const shot = async (cdp, name) => { await sleep(800); return cdp.screenshot(join(SHOTS, `${name}.jpg`)); };
const drawerText = (cdp, id) => cdp.text(`[data-testid="${id}"]`);
const drawerCount = (cdp, id) => cdp.eval(`document.querySelectorAll('[data-testid="${id}"]').length`);

/** 点抽屉右上角的 ✕，等抽屉从页面上消失。 */
async function closeDrawer(cdp) {
  await cdp.click(".el-drawer .el-drawer__close-btn");
  await cdp.waitFor(`!document.querySelector('[data-testid="council-drawer"]')`, { what: "抽屉关闭" });
}

async function main() {
  await resetWorld();
  base = await stats();
  // 视口要够高：节点出结果后会长高，参数面板（含「生成」按钮）被挤到下面，视口外的按钮点不到。
  // 浏览器档案也每次从零开始（本地草稿、缓存都不带过来）
  const profileDir = join(SMOKE_ROOT, "edge_profile_council");
  rmSync(profileDir, { recursive: true, force: true });
  const edge = await launchEdge({ port: 9333, width: 1440, height: 1400, profileDir });
  const cdp = await Cdp.attach(9333);
  await cdp.init();
  try {
    // ① 评审会节点：生成 → 角标 → 抽屉（会还在开） ----------------------------------------------------------
    await openCanvas(cdp);
    check("① 还没开会时节点上没有评审角标", !(await cdp.exists(`${nodeSel(ID.council)} [data-testid="council-chip"]`)));
    await selectNode(cdp, ID.council);
    await clickGenerate(cdp, ID.council);
    await cdp.waitFor(`/评审中/.test((document.querySelector('${nodeSel(ID.council)} [data-testid="council-chip"]') || {}).innerText || '')`, { timeout: 30_000, what: "节点上出现「评审中」角标" });
    const runningChip = (await cdp.text(`${nodeSel(ID.council)} [data-testid="council-chip"]`)).trim();
    check("① 节点角标说「评审中 · 第 N 轮」", /^评审中 · 第 \d 轮$/.test(runningChip), runningChip);
    await shot(cdp, "10-council-running");

    await cdp.click(`${nodeSel(ID.council)} [data-testid="council-chip"]`);
    await cdp.waitFor(`!!document.querySelector('[data-testid="council-drawer"]') && !!document.querySelector('[data-testid="council-status"]')`, { what: "抽屉打开并读到评审记录" });
    const statusAtOpen = (await drawerText(cdp, "council-status")).trim();
    check("① 抽屉在会还没开完时打开：状态是「评审中」", /评审中/.test(statusAtOpen), statusAtOpen);
    await cdp.waitFor(`/评审通过 · 2 轮/.test((document.querySelector('[data-testid="council-status"]') || {}).innerText || '')`, { timeout: 60_000, what: "抽屉里的状态自己更新成「评审通过 · 2 轮」" });
    check("① 不用关抽屉，状态自己更新成「评审通过 · 2 轮」", true);

    // ② 抽屉内容 ---------------------------------------------------------------------------------------
    check("② 抽屉里有 2 轮", (await drawerCount(cdp, "council-round")) === 2, `${await drawerCount(cdp, "council-round")} 轮`);
    check("② 抽屉里有 4 条评审意见（2 轮 × 2 位评审）", (await drawerCount(cdp, "council-opinion")) === 4, `${await drawerCount(cdp, "council-opinion")} 条`);
    check("② 只有第 1 轮有修改员的新稿", (await drawerCount(cdp, "council-revision")) === 1);
    const finalText = await drawerText(cdp, "council-final");
    check("② 定稿原文一字不差", finalText === FINAL, finalText ?? "(没有定稿)");
    const speaker = (await drawerText(cdp, "council-speaker")).trim();
    check("② 发言人写的是设置里的文本模型 council_chat", speaker === "council_chat", speaker);
    const drawerAll = await drawerText(cdp, "council-drawer");
    check("② 第 1 轮评审的必改项写出来了，两轮的结果分别是「需要修改」「通过」", /未通过 · 1 条必改项/.test(drawerAll) && /需要修改/.test(drawerAll) && /第 2 轮\s*通过/.test(drawerAll.replace(/\n+/g, " ")),
      drawerAll.replace(/\s+/g, " ").slice(0, 200));
    const spent = await delta();
    check("② 假上游只被发言 4 次评审 + 1 次修改员（没有多开会）", spent.critics === 4 && spent.revisers === 1, `评审 ${spent.critics} 次，修改员 ${spent.revisers} 次`);
    await shot(cdp, "11-council-drawer");
    await closeDrawer(cdp);

    await cdp.waitFor(`/评审通过 · 2 轮/.test((document.querySelector('${nodeSel(ID.council)} [data-testid="council-chip"]') || {}).innerText || '')`, { what: "节点角标变成「评审通过 · 2 轮」" });
    check("② 抽屉关上后，节点角标说「评审通过 · 2 轮」", true);
    await cdp.waitFor(`/已完成/.test((document.querySelector('${nodeSel(ID.council)} .node-heading small') || {}).innerText || '')`, { timeout: 30_000, what: "评审会节点走到「已完成」" });
    check("② 评审会节点走到「已完成」", true);
    await shot(cdp, "12-council-node-done");

    // ③ 视频节点：审批卡的评审区 + 高亮 -----------------------------------------------------------------
    await selectNode(cdp, ID.video);
    await clickGenerate(cdp, ID.video);
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-node-overlay"]')`, { what: "视频节点等待批准" });
    await cdp.click('[data-testid="gate-node-review"]');
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-dialog"]')`, { what: "审批对话框" });
    await cdp.waitFor(`/修改稿/.test((document.querySelector('[data-testid="gate-prompt"]') || {}).innerText || '')`, { what: "审批卡显示提示词" });
    // 评审会定稿的内容读出来之后（要读那场会的记录），高亮才会出现
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-unreviewed"]')`, { timeout: 20_000, what: "评审之后追加的内容被高亮" });
    const prompt = await cdp.text('[data-testid="gate-prompt"]');
    check("③ 审批卡上的提示词是「评审定稿 + 换行 + 追加的话」，一字不差", prompt === `${FINAL}\n${EXTRA}`, JSON.stringify(prompt));
    const marks = await cdp.eval(`[...document.querySelectorAll('[data-testid="gate-unreviewed"]')].map(item => item.innerText)`);
    check("③ 高亮的只有评审之后追加的那一句，定稿本身没有被高亮", marks.length === 1 && marks[0] === EXTRA, JSON.stringify(marks));
    const legend = (await cdp.text('[data-testid="gate-coverage"]')).trim();
    check("③ 图例说明有 8 个字没经过评审", legend === "黄底的 8 个字是评审会定稿之外的内容（评审之后追加的），没有经过评审。", legend);
    const councilLine = (await cdp.text('[data-testid="gate-council"]')).replace(/\s+/g, " ").trim();
    check("③ 审批卡写明评审会结论「通过」，并带「查看评审过程」", /^评审会：通过/.test(councilLine) && await cdp.exists('[data-testid="gate-council-open"]'), councilLine);
    await shot(cdp, "13-approval-highlight");

    await cdp.click('[data-testid="gate-council-open"]');
    await cdp.waitFor(`!!document.querySelector('[data-testid="council-drawer"]') && /评审通过 · 2 轮/.test((document.querySelector('[data-testid="council-status"]') || {}).innerText || '')`, { what: "从审批卡打开同一场会的抽屉" });
    check("③ 点「查看评审过程」：按评审记录号打开同一场会（评审通过 · 2 轮）", true);
    const finalAgain = await drawerText(cdp, "council-final");
    check("③ 抽屉里的定稿与评审会节点上的是同一份", finalAgain === FINAL, finalAgain ?? "(没有定稿)");
    // 抽屉是从右边滑进来的：等它停稳再量位置，滑到一半时抽屉中心点还在视口之外，elementFromPoint 只会返回 null。
    await cdp.waitFor(`(() => { const d = document.querySelector('[data-testid="council-drawer"]')?.closest('.el-drawer'); if (!d) return false; const r = d.getBoundingClientRect(); return r.width > 0 && r.right <= innerWidth + 1; })()`, { what: "抽屉滑入停稳" });
    const onTop = await cdp.eval(`(() => {
      const drawer = document.querySelector('[data-testid="council-drawer"]').closest('.el-drawer'); const r = drawer.getBoundingClientRect();
      const hit = document.elementFromPoint(r.left + r.width / 2, r.top + 120);
      return hit ? (hit.closest('.el-drawer') ? 'drawer' : (hit.tagName + '.' + hit.className)) : null;
    })()`);
    check("③ 抽屉盖在审批对话框上面（不是被压在下面）", onTop === "drawer", `抽屉中心点上最上层的是：${onTop}`);
    await shot(cdp, "14-approval-drawer");
    await closeDrawer(cdp);
    await cdp.click('[data-testid="gate-reject"]');
    await cdp.waitFor(`!document.querySelector('[data-testid="gate-dialog"]')`, { what: "收尾：驳回" });
    check("③ 看审批卡没有让上游多出一次提交", (await delta()).submits === 0, `视频上游提交 ${(await delta()).submits} 次`);

    // ④ 评审会没开成：失败层写出真实原因 -----------------------------------------------------------------
    const set = await api("PUT", "/settings", { "council.model": BAD_MODEL });
    check("④ 把发言模型改成不存在的", set.status < 300, `HTTP ${set.status}`);
    await selectNode(cdp, ID.bad);
    await clickGenerate(cdp, ID.bad);
    await cdp.waitFor(`!!document.querySelector('${nodeSel(ID.bad)} [data-testid="council-failed-reason"]')`, { timeout: 60_000, what: "失败层里出现评审会的失败原因" });
    const reason = (await cdp.text(`${nodeSel(ID.bad)} [data-testid="council-failed-reason"]`)).trim();
    check(`④ 失败层写出真实原因（含出问题的模型名「${BAD_MODEL}」）`, reason.includes(BAD_MODEL), reason);
    const overlay = (await cdp.text(`${nodeSel(ID.bad)} .node-status-overlay.failed`)).replace(/\s+/g, " ");
    check("④ 失败层上原有的笼统文案还在（评审会的原因是补充，不是替换）", /生成失败/.test(overlay), overlay);
    check("④ 一轮都没开过的会不给「查看评审过程」", !(await cdp.exists(`${nodeSel(ID.bad)} [data-testid="council-failed-open"]`)));
    check("④ 失败的节点上没有评审角标（失败层盖住它）", !(await cdp.exists(`${nodeSel(ID.bad)} [data-testid="council-chip"]`)));
    await shot(cdp, "15-council-failed");
    const after = await delta();
    check("④ 没开成的会没有向假上游发言（仍是 4 + 1）", after.critics === 4 && after.revisers === 1, `评审 ${after.critics} 次，修改员 ${after.revisers} 次`);

    // ⑤ 轮数用完没通过的会 + 策略要求评审：审批卡与抽屉 -----------------------------------------------------------
    // 用接口造：一场只开 1 轮的会（第 1 轮评审不通过、修改员改完就没有下一轮了），再造一条用它的定稿的视频。
    await api("PUT", "/settings", { "council.model": "council_chat", "council.rounds": 1 });
    const blockGen = await acceptDirect({ nodeId: "n_api_council_b", operation: "text2text", modelCode: "taihang_council", text: DRAFT_B });
    const blockRun = await waitCouncilSettled(blockGen);
    await api("PUT", "/settings", { "council.rounds": 3 });
    check("⑤ 只开 1 轮的会：开完了，没通过，原因是轮数用完", blockRun.status === "done" && blockRun.verdict === "BLOCKED" && blockRun.note === "rounds_exhausted" && blockRun.finalText === FINAL_B,
      `${blockRun.status} / ${blockRun.verdict} / ${blockRun.note}`);
    await setPolicy({ requireCouncil: true });
    await acceptDirect({ nodeId: "n_api_video_b", operation: "text2video", modelCode: "gate_video", durationSec: 5, text: FINAL_B, params: { aspect_ratio: "9:16" } });
    await openPendingReview(cdp);
    await cdp.waitFor(`!!document.querySelector('[data-testid="gate-coverage"]')`, { what: "读到评审记录后审批卡给出覆盖说明" });
    const blockedLine = (await cdp.text('[data-testid="gate-council"]')).replace(/\s+/g, " ").trim();
    check("⑤ 审批卡写「评审会：未通过」，并带「查看评审过程」", /^评审会：未通过/.test(blockedLine) && await cdp.exists('[data-testid="gate-council-open"]'), blockedLine);
    const fullLegend = (await cdp.text('[data-testid="gate-coverage"]')).trim();
    check("⑤ 整段提示词就是评审过的那一版：图例这么说，没有黄底", fullLegend === "整段提示词就是评审会评过的那一版。" && !(await cdp.exists('[data-testid="gate-unreviewed"]')), fullLegend);
    const blockedHint = (await cdp.text('[data-testid="gate-blocked"]')) ?? "";
    check("⑤ 策略要求评审 + 会没通过：要放行「评审会」，没放行时「批准」点不了", await cdp.exists('[data-testid="gate-override-council"]')
      && (await cdp.eval(`document.querySelector('[data-testid="gate-approve"]').disabled`)) === true && blockedHint.trim() !== "", blockedHint);
    const overrides = await cdp.eval(`[...document.querySelectorAll('[data-testid^="gate-override-"]')].map(item => item.dataset.testid)`);
    for (const testid of overrides) await cdp.click(`[data-testid="${testid}"]`);
    await cdp.waitFor(`(() => { const b = document.querySelector('[data-testid="gate-approve"]'); return !!b && !b.disabled; })()`, { what: "放行之后「批准」可点" });
    check("⑤ 只要放行「评审会」一项（定稿过机检）；放行之后「批准」才可点", overrides.join() === "gate-override-council", overrides.join());
    await shot(cdp, "16-approval-blocked");

    await cdp.click('[data-testid="gate-council-open"]');
    await cdp.waitFor(`!!document.querySelector('[data-testid="council-drawer"]') && /未通过评审 · 1 轮/.test((document.querySelector('[data-testid="council-status"]') || {}).innerText || '')`, { what: "抽屉里是「未通过评审 · 1 轮」" });
    const blockedDrawer = (await drawerText(cdp, "council-drawer")).replace(/\s+/g, " ");
    check("⑤ 抽屉说「没有通过评审」，并写明原因（轮数用完了，仍有必改项没改掉）", await cdp.exists('[data-testid="council-blocked"]')
      && /没有通过评审/.test(blockedDrawer) && /轮数用完了，仍有必改项没改掉/.test(blockedDrawer), blockedDrawer.slice(0, 160));
    check("⑤ 定稿的标题是「最后一版方案（没有通过评审）」，内容是最后一版修改稿", /最后一版方案（没有通过评审）/.test(blockedDrawer) && (await drawerText(cdp, "council-final")) === FINAL_B);
    const revisionHead = (await cdp.text('[data-testid="council-revision"]')) ?? "";
    check("⑤ 最后一版修改稿标明「之后没有再评审」", /最后一版，之后没有再评审/.test(revisionHead), revisionHead.replace(/\s+/g, " "));
    await shot(cdp, "17-council-blocked-drawer");
    await closeDrawer(cdp);
    await cdp.click('[data-testid="gate-reject"]');
    await cdp.waitFor(`!document.querySelector('[data-testid="gate-dialog"]')`, { what: "收尾：驳回" });

    // ⑥ 没评审过的视频 + 策略要求评审 -----------------------------------------------------------------------
    await acceptDirect({ nodeId: "n_api_video_plain", operation: "text2video", modelCode: "gate_video", durationSec: 5, text: PLAIN, params: { aspect_ratio: "9:16" } });
    await openPendingReview(cdp);
    const plainLine = ((await cdp.text('[data-testid="gate-council"]')) ?? "").replace(/\s+/g, " ").trim();
    check("⑥ 没评审过又要求评审：写「按策略需要过评审会，还没有评审结论」，没有「查看评审过程」", plainLine === "按策略需要过评审会，还没有评审结论" && !(await cdp.exists('[data-testid="gate-council-open"]')), plainLine);
    check("⑥ 没有评审定稿可对：不涂黄、不写图例", !(await cdp.exists('[data-testid="gate-unreviewed"]')) && !(await cdp.exists('[data-testid="gate-coverage"]')));
    check("⑥ 要放行「评审会」，没放行时「批准」点不了", await cdp.exists('[data-testid="gate-override-council"]')
      && (await cdp.eval(`document.querySelector('[data-testid="gate-approve"]').disabled`)) === true);
    await shot(cdp, "18-approval-no-council");
    await cdp.click('[data-testid="gate-reject"]');
    await cdp.waitFor(`!document.querySelector('[data-testid="gate-dialog"]')`, { what: "收尾：驳回" });
    // 前面为了让徽标重新读待批准列表，页面已经重载过两次：评审会节点是从「这个节点号最近一次的生成」接回来的，角标要跟着回来
    await cdp.waitFor(`/评审通过 · 2 轮/.test((document.querySelector('${nodeSel(ID.council)} [data-testid="council-chip"]') || {}).innerText || '')`, { timeout: 15_000, what: "重载页面后评审会节点的角标还在" });
    check("⑥ 重载页面后，评审会节点的角标还在（评审通过 · 2 轮）：已落定的任务读一次最终状态", true);
    check("⑥ 两条用接口造的视频都没有提交上游", (await delta()).submits === 0, `视频上游提交 ${(await delta()).submits} 次`);
    const finalCounts = await delta();
    check("⑤ 只开 1 轮的会向假上游发言 2 次评审 + 1 次修改员（累计 6 + 2）", finalCounts.critics === 6 && finalCounts.revisers === 2, `评审 ${finalCounts.critics} 次，修改员 ${finalCounts.revisers} 次`);
    // ⑦ 页面里不能有意外的错误 ---------------------------------------------------------------------------
    // 评审记录在会开起来之前读是 404（角标 / 失败层先问，会随后才建）—— 是预期里的「还没有」，界面按「没有」处理，不报错。
    const allowed = [/HTTP 404 .*\/api\/v1\/generations\/\d+\/council$/];
    const unexpected = cdp.problems.filter(line => !allowed.some(re => re.test(line)));
    check("⑦ 浏览器里没有意外的控制台错误 / 未捕获异常 / 接口失败", unexpected.length === 0, unexpected.slice(0, 5).join(" ¦ "));
  } catch (error) {
    check("脚本中断", false, error.message);
    console.log(`  当前页面：${await cdp.eval("location.href").catch(() => "(读不到)")}；可见性：${await cdp.eval("document.visibilityState").catch(() => "(读不到)")}`);
    for (const line of cdp.problems.slice(0, 8)) console.log(`  页面问题：${line}`);
    await shot(cdp, "99-council-failure").catch(() => undefined);
  } finally {
    // 不管成败，发言设置与闸门策略复位（别把坏模型、只开 1 轮、要求评审留给下一个脚本）
    await api("PUT", "/settings", { "council.model": "council_chat", "council.rounds": 3 }).catch(() => undefined);
    await setPolicy({ requireCouncil: false }).catch(() => undefined);
    cdp.close();
    await killEdge(edge);
  }

  const failed = results.filter(item => !item.ok);
  console.log(`\n${results.length - failed.length}/${results.length} 通过；截图：${SHOTS}`);
  process.exit(failed.length === 0 ? 0 : 1);
}

await main();
