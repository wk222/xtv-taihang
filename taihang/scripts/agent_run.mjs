// 内置智能体真跑驱动：建会话 → 发要求 → 等这一轮结束（或停在问答卡/待批准）→ 打印智能体做了什么，再读画布。
//   node taihang/scripts/agent_run.mjs "<要求>" [--answer "<回答卡片/批准的文字>"] [--timeout 300]
// 环境信息来自 <AGENT_ROOT>\agent.json（agent_up.ps1 写的）。全程不打印密钥，也不会批准任何付费视频。
import fs from "node:fs";
import path from "node:path";

const ROOT = process.env.AGENT_ROOT || "F:\\xtv_fast\\agent";
const info = JSON.parse(fs.readFileSync(path.join(ROOT, "agent.json"), "utf8"));
const args = process.argv.slice(2);
const flag = n => { const i = args.indexOf(n); return i >= 0 ? args[i + 1] : undefined; };
const flagVals = ["--answer", "--timeout", "--skill", "--project", "--session", "--model", "--prefer"].map(flag);
const text = args.find(a => !a.startsWith("--") && !flagVals.includes(a));
const projectId = flag("--project") || info.projectId;
const timeoutMs = Number(flag("--timeout") || 300) * 1000;
const sleep = ms => new Promise(r => setTimeout(r, ms));
const log = s => console.log(`[${new Date().toTimeString().slice(0, 8)}] ${s}`);
const cut = (s, n = 300) => (s ?? "").replace(/\s+/g, " ").slice(0, n);

async function api(method, p, body, headers = {}) {
  const res = await fetch(`${info.api}/api/v1${p}`, {
    method, headers: { "Content-Type": "application/json", ...headers }, body: body === undefined ? undefined : JSON.stringify(body)
  });
  const t = await res.text();
  let json = {};
  try { json = t ? JSON.parse(t) : {}; } catch { json = { raw: t.slice(0, 200) }; }
  return { status: res.status, json };
}
const must = (r, what) => { if (r.status >= 300) throw new Error(`${what}失败：HTTP ${r.status} ${JSON.stringify(r.json).slice(0, 500)}`); return r.json; };

async function canvasSummary() {
  const d = must(await api("GET", `/projects/${projectId}`), "取项目");
  const c = d.canvasData ?? d.canvas ?? {};
  const nodes = c.nodes ?? [], edges = c.edges ?? [];
  console.log(`\n=== 画布：${nodes.length} 个节点，${edges.length} 条连线（版本 ${d.canvasVersion ?? d.version ?? "?"}）===`);
  for (const n of nodes) console.log(`  · ${n.id} [${n.type}] ${n.title ?? ""} ｜ ${cut(JSON.stringify(n.params ?? {}), 160)}`);
  for (const e of edges) console.log(`  → ${e.source} ⟶ ${e.target}`);
}

// --prefer "关键词,关键词"：选项标签含关键词的优先（按关键词顺序），否则选第一个
const prefer = (flag("--prefer") || "").split(",").map(s => s.trim()).filter(Boolean);
function pick(options = []) {
  for (const k of prefer) { const o = options.find(o => (o.label ?? "").includes(k)); if (o) return o.id; }
  return options[0]?.id;
}

async function main() {
  if (!text && !flag("--session")) throw new Error('用法：agent_run.mjs "<要求>" [--skill 码] [--project 号] [--session 号（续跑）] [--timeout 秒]');
  const created = flag("--session") ? { sessionId: flag("--session"), turnId: "-" } : must(await api("POST", "/agent/sessions", {
    projectId: projectId, title: "真跑", message: { text },
    ...(flag("--skill") ? { skillCode: flag("--skill") } : {}),
    ...(flag("--model") ? { prefs: { reasoning: { model: flag("--model") } } } : {})
  }, { "Idempotency-Key": `agent-run-${Date.now().toString(36)}` }), "建会话");
  const sid = created.sessionId;
  log(`会话 ${sid} 已建，轮 ${created.turnId}，开始等智能体（上限 ${timeoutMs / 1000} 秒）`);

  const t0 = Date.now();
  let last = "";
  let answered = 0;
  for (;;) {
    const s = must(await api("GET", `/agent/sessions/${sid}`), "取会话");
    const st = s.session?.state ?? s.state;
    if (st !== last) { last = st; log(`会话状态：${st}（${Math.round((Date.now() - t0) / 1000)} 秒）`); }
    if (["awaiting_input", "awaiting_approval"].includes(st) && (s.pendingCards ?? []).length && answered < 8) {
      // 自动作答：问答卡选第一个（推荐）选项；规划确认/预算卡同意；其余卡停下来给人看。付费视频的批准闸门不在这里，永远不碰。
      const card = s.pendingCards[0];
      let submission = null;
      if (card.kind === "questions") {
        submission = { answers: (card.payload.questions ?? []).map(q => ({ questionId: q.id, selected: [pick(q.options)].filter(Boolean) })) };
      } else if (card.kind === "choice") {
        submission = { selected: [pick(card.payload.options)].filter(Boolean) };
      } else if (card.kind === "plan_confirm" || card.kind === "budget") {
        submission = { decision: "approve" };
      }
      if (!submission) { log(`遇到「${card.kind}」卡，停下来给人看：${cut(JSON.stringify(card.payload), 400)}`); break; }
      log(`自动作答 ${card.kind} 卡：${cut(JSON.stringify(submission), 200)}`);
      must(await api("POST", `/agent/sessions/${sid}/cards/${card.id}/submit`, { submission }), "提交卡片");
      answered++; last = "";
      await sleep(1500);
      continue;
    }
    if (st === "waiting_task") {
      // 智能体在等视频任务：若任务停在批准闸门，就是等人批准，这一段到此为止（本驱动永远不批准）
      const pend = (await api("GET", "/gate/pending")).json.items ?? [];
      if (pend.length) { log(`智能体在等批准：闸门里有 ${pend.length} 条待批准任务，到此为止（不批准）`); break; }
    }
    if (["idle", "awaiting_input", "awaiting_approval", "failed", "cancelled"].includes(st)) break;
    if (Date.now() - t0 > timeoutMs) { log("超时，停止本轮"); await api("POST", `/agent/sessions/${sid}/stop`, {}); break; }
    await sleep(2000);
  }

  const page = must(await api("GET", `/agent/sessions/${sid}/messages?limit=200`), "取消息");
  console.log("\n=== 对话 ===");
  for (const m of page.items ?? []) {
    if (m.role === "user") console.log(`用户：${cut(m.content, 200)}`);
    else if (m.role === "assistant") {
      const calls = Array.isArray(m.toolCalls) ? m.toolCalls.map(c => c.name ?? c.function?.name).join(",") : "";
      console.log(`智能体：${cut(m.content, 500)}${calls ? ` ｜ 调工具：${calls}` : ""}`);
    }
  }
  console.log("\n=== 步骤 ===");
  for (const s of page.steps ?? []) console.log(`  ${s.tool} → ${s.status}${s.errorMessage ? "｜" + cut(s.errorMessage, 200) : ""}｜${cut(JSON.stringify(s.display), 160)}`);
  for (const c of page.cards ?? []) console.log(`  卡片 ${c.kind}（${c.status}）：${cut(JSON.stringify(c.payload), 400)}`);
  for (const t of page.turns ?? []) console.log(`  轮 ${t.id}：${t.status} 模型 ${t.modelCode} 调用 ${t.callCount} 次 ${t.errorCode ? `错误 ${t.errorCode} ${cut(t.errorMessage, 200)}` : ""}`);
  await canvasSummary();
  console.log(`\n会话 ${sid}；项目 ${projectId}`);
}
main().catch(e => { console.error("✖", e.message); process.exit(1); });
