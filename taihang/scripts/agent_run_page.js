// 在桌面版页面里（经 cdp_eval.mjs 执行）真跑一集：建会话（可放进系列）→ 自动答问答 / 规划确认 → 停在批准闸门，不批准。
// 用法：把下面的 CFG 改好后  node taihang/scripts/cdp_eval.mjs "@taihang/scripts/agent_run_page.js"
// 与 agent_run.mjs 同一套逻辑，只是走桌面版自己的进程内接口（桌面版没有对外端口）。永远不批准付费视频。
(async () => {
  const CFG = { folderId: "", name: "第1集", text: "做第1集", timeoutSec: 600, prefer: [], sessionId: "", projectId: "" };
  Object.assign(CFG, globalThis.__AGENT_CFG ?? {});
  const sleep = ms => new Promise(r => setTimeout(r, ms));
  const cut = (s, n = 300) => String(s ?? "").replace(/\s+/g, " ").slice(0, n);
  const api = async (method, p, body, headers = {}) => {
    const res = await fetch("/api/v1" + p, { method, headers: { "content-type": "application/json", ...headers }, body: body === undefined ? undefined : JSON.stringify(body) });
    const t = await res.text();
    let json = {}; try { json = t ? JSON.parse(t) : {}; } catch { json = { raw: t.slice(0, 200) }; }
    return { status: res.status, json };
  };
  const must = (r, what) => { if (r.status >= 300) throw new Error(`${what}失败：HTTP ${r.status} ${JSON.stringify(r.json).slice(0, 400)}`); return r.json; };
  const pick = (options = []) => { for (const k of CFG.prefer) { const o = options.find(o => (o.label ?? "").includes(k)); if (o) return o.id; } return options[0]?.id; };

  const idem = { "Idempotency-Key": `page-run-${Date.now().toString(36)}` };
  let sid, projectId;
  if (CFG.sessionId) {
    // 续跑：在已有会话里再说一句（CFG.projectId 必填，用来读画布）
    sid = CFG.sessionId; projectId = CFG.projectId;
    must(await api("POST", `/agent/sessions/${sid}/messages`, { text: CFG.text }, idem), "发消息");
  } else {
    const created = must(await api("POST", "/agent/sessions", {
      createProject: { name: CFG.name, ...(CFG.folderId ? { folderId: CFG.folderId } : {}) },
      message: { text: CFG.text },
    }, idem), "建会话");
    sid = created.sessionId; projectId = created.projectId;
  }
  const t0 = Date.now(); const log = []; let last = "", answered = 0, endReason = "";
  for (;;) {
    const s = must(await api("GET", `/agent/sessions/${sid}`), "取会话");
    const st = s.session?.state ?? s.state;
    if (st !== last) { last = st; log.push(`${Math.round((Date.now() - t0) / 1000)}s 状态 ${st}`); }
    if (["awaiting_input", "awaiting_approval"].includes(st) && (s.pendingCards ?? []).length && answered < 10) {
      const card = s.pendingCards[0]; let sub = null;
      if (card.kind === "questions") sub = { answers: (card.payload.questions ?? []).map(q => ({ questionId: q.id, selected: [pick(q.options)].filter(Boolean) })) };
      else if (card.kind === "choice") sub = { selected: [pick(card.payload.options)].filter(Boolean) };
      else if (card.kind === "plan_confirm" || card.kind === "budget") sub = { decision: "approve" };
      if (!sub) { endReason = `遇到「${card.kind}」卡，停下来给人看：${cut(JSON.stringify(card.payload), 300)}`; break; }
      log.push(`自动作答 ${card.kind}：${cut(JSON.stringify(sub), 160)}`);
      must(await api("POST", `/agent/sessions/${sid}/cards/${card.id}/submit`, { submission: sub }), "提交卡片");
      answered++; last = ""; await sleep(1500); continue;
    }
    if (st === "waiting_task") {
      // 只算本项目的待批准任务；全工作区的会把别的集的旧任务算进来，误判为“已到闸门”
      const pend = ((await api("GET", "/gate/pending")).json.items ?? []).filter(x => String(x.projectId) === String(projectId));
      if (pend.length) { endReason = `智能体在等批准：闸门里有 ${pend.length} 条待批准任务（不批准）`; break; }
    }
    if (["idle", "awaiting_input", "awaiting_approval", "failed", "cancelled"].includes(st)) { endReason = `会话进入 ${st}`; break; }
    if (Date.now() - t0 > CFG.timeoutSec * 1000) { endReason = "超时，停止本轮"; await api("POST", `/agent/sessions/${sid}/stop`, {}); break; }
    await sleep(2500);
  }
  const page = must(await api("GET", `/agent/sessions/${sid}/messages?limit=200`), "取消息");
  const msgs = (page.items ?? []).map(m => m.role === "user" ? `用户：${cut(m.content, 160)}`
    : `智能体：${cut(m.content, 700)}${Array.isArray(m.toolCalls) && m.toolCalls.length ? " ｜工具：" + m.toolCalls.map(c => c.name ?? c.function?.name).join(",") : ""}`);
  const steps = (page.steps ?? []).map(s => `${s.tool}→${s.status}${s.errorMessage ? "｜" + cut(s.errorMessage, 160) : ""}`);
  const turns = (page.turns ?? []).map(t => `轮${t.id}:${t.status} ${t.modelCode} 调用${t.callCount}次${t.errorCode ? " 错误" + t.errorCode + " " + cut(t.errorMessage, 160) : ""}`);
  const d = must(await api("GET", `/projects/${projectId}`), "取项目");
  const c = d.canvasData ?? d.canvas ?? {};
  const nodes = (c.nodes ?? []).map(n => `${n.id}[${n.type}] ${n.title ?? ""} ${cut(JSON.stringify(n.params ?? {}), 140)}`);
  const edges = (c.edges ?? []).map(e => `${e.source}→${e.target}`);
  return JSON.stringify({ sessionId: sid, projectId, endReason, log, msgs, steps, turns, nodes, edges }, null, 1);
})()
