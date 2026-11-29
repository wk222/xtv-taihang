// 真跑驱动：评审会（真实文本模型）→ 闸门 → 视频（muse，经 musebridge）。分两段，中间让人看一眼定稿：
//   node taihang/scripts/real_run.mjs council            开一场评审会，打印每一轮的机检/意见/修改，存定稿
//   node taihang/scripts/real_run.mjs video [--approve]  用定稿提交 10 秒 9:16 视频；--approve 才批准并等出片、下载、对账
// 环境信息来自 <REAL_ROOT>\real.json（real_up.ps1 写的）。全程不打印任何密钥。
import fs from "node:fs";
import path from "node:path";
import { spawnSync } from "node:child_process";

const ROOT = process.env.REAL_ROOT || "F:\\tabtv_fast\\real";
const info = JSON.parse(fs.readFileSync(path.join(ROOT, "real.json"), "utf8"));
const STATE = path.join(ROOT, "real_state.json");
const OUT_DIR = process.env.REAL_OUT || "D:\\AI短剧\\output\\tabtv_real";
const sleep = ms => new Promise(r => setTimeout(r, ms));
const stage = process.argv[2];
const approve = process.argv.includes("--approve");
const RUN = Date.now().toString(36);

async function api(method, p, body, headers = {}) {
  const res = await fetch(`${info.api}/api/v1${p}`, {
    method, headers: { "Content-Type": "application/json", ...headers }, body: body === undefined ? undefined : JSON.stringify(body)
  });
  const text = await res.text();
  let json = {};
  try { json = text ? JSON.parse(text) : {}; } catch { json = { raw: text.slice(0, 200) }; }
  return { status: res.status, json };
}
const must = (res, what) => {
  if (res.status >= 300) throw new Error(`${what}失败：HTTP ${res.status} ${JSON.stringify(res.json).slice(0, 400)}`);
  return res.json;
};
const log = s => console.log(`[${new Date().toTimeString().slice(0, 8)}] ${s}`);

async function waitGeneration(id, timeoutMs, label) {
  const t0 = Date.now();
  let last = "";
  while (Date.now() - t0 < timeoutMs) {
    const g = (await api("GET", `/generations/${id}`)).json;
    if (g.status !== last) { last = g.status; log(`${label}：${g.status}（已 ${Math.round((Date.now() - t0) / 1000)} 秒）`); }
    if (["success", "failed", "cancelled"].includes(g.status)) return g;
    await sleep(2000);
  }
  throw new Error(`${label} ${Math.round(timeoutMs / 1000)} 秒内没结束`);
}

function printCouncil(run) {
  console.log(`\n=== 评审会 #${run.id}：${run.status} / 结论 ${run.verdict || "-"} / 备注 ${run.note || "-"} ===`);
  for (const [i, r] of (run.rounds ?? []).entries()) {
    const errs = (r.lint?.errors ?? []).map(e => e.code ?? e.message ?? JSON.stringify(e));
    console.log(`-- 第 ${i + 1} 轮：${r.passed ? "通过" : "未通过"}；机检错误 ${errs.length}${errs.length ? "（" + errs.join("、") + "）" : ""}`);
    for (const o of r.opinions ?? []) {
      const issues = (o.issues ?? []).slice(0, 3);
      console.log(`   · ${o.role}：${o.passed ? "通过" : "必改"}${issues.length ? " ｜ " + issues.join(" / ") : ""}${(o.suggestions ?? []).length ? `（另有 ${o.suggestions.length} 条建议）` : ""}`);
    }
    if (r.revision?.text) console.log(`   ↳ 修改员新稿：${r.revision.text}`);
  }
  console.log(`\n定稿（${(run.finalText ?? "").length} 字）：\n${run.finalText}\n`);
}

/** 初稿：默认用 real.json 里的；--draft-file <路径> 换一份（UTF-8 文本）。 */
function draftText() {
  const i = process.argv.indexOf("--draft-file");
  return i > 0 ? fs.readFileSync(process.argv[i + 1], "utf8").trim() : info.draft;
}

async function stageCouncil() {
  // --speaker agentgo|qwen：这场会由谁发言（写全局设置 council.model；agentgo 是保留名）
  const si = process.argv.indexOf("--speaker");
  if (si > 0) {
    const who = process.argv[si + 1];
    must(await api("PUT", "/settings", { "council.model": who === "agentgo" ? "agentgo" : "council_qwen" }), "设发言人");
    log(`发言人：${who === "agentgo" ? "AgentGo（常驻会话）" : "千问（secretary-api）"}`);
  }
  const res = await api("POST", "/generations", {
    projectId: info.projectId, nodeId: "n_council", operation: "text2text", modelCode: "taihang_council",
    count: 1, text: draftText(), params: {}, inputs: []
  }, { "Idempotency-Key": `real-council-${RUN}` });
  const gen = must(res, "受理评审会任务");
  log(`评审会任务 ${gen.id} 已受理，真实模型开会中（每次发言约 5~40 秒）…`);
  const done = await waitGeneration(gen.id, 15 * 60_000, "评审会");
  const run = must(await api("GET", `/generations/${gen.id}/council`), "取评审记录");
  printCouncil(run);
  fs.writeFileSync(STATE, JSON.stringify({ councilGenId: gen.id, runId: run.id, verdict: run.verdict, finalText: run.finalText }, null, 2));
  if (done.status !== "success") throw new Error(`评审会任务状态 ${done.status}`);
  log(`已存定稿到 ${STATE}`);
}

function probe(file) {
  // 本机只有 ffmpeg（没有 ffprobe）：`ffmpeg -i` 把信息打在 stderr
  const r = spawnSync(process.env.FFMPEG || "ffmpeg", ["-hide_banner", "-i", file], { encoding: "utf8" });
  const text = `${r.stderr ?? ""}`;
  const d = /Duration: (\d+):(\d+):(\d+\.\d+)/.exec(text);
  const v = /Video: (\w+).*?, (\d{2,5})x(\d{2,5})/.exec(text);
  const hasAudio = /Audio: /.test(text);
  if (!d && !v) return { error: (r.error?.message || text || "ffmpeg 不可用").slice(0, 200) };
  return { codec: v?.[1], width: v && Number(v[2]), height: v && Number(v[3]), seconds: d && Number(d[1]) * 3600 + Number(d[2]) * 60 + Number(d[3]), hasAudio, bytes: fs.statSync(file).size };
}

async function stageVideo() {
  const st = JSON.parse(fs.readFileSync(STATE, "utf8"));
  // 上一次只看卡没批的待批准任务先驳回，免得队列里堆着
  for (const item of (await api("GET", "/gate/pending")).json.items ?? []) await api("POST", `/generations/${item.generationId}/reject`, { note: "真跑复位" });
  const ledgerBefore = (await api("GET", "/gate/ledger")).json;
  const res = await api("POST", "/generations", {
    projectId: info.projectId, nodeId: "n_video", operation: "text2video", modelCode: "muse_video",
    count: 1, durationSec: 10, text: st.finalText, params: { aspect_ratio: "9:16", duration: 10 }, inputs: []   // 协议层只认 params.duration；顶层 durationSec 只管计价，两处要一致
  }, { "Idempotency-Key": `real-video-${RUN}` });
  const gen = must(res, "受理视频任务");
  log(`视频任务 ${gen.id}：${gen.status}`);
  const card = must(await api("GET", `/generations/${gen.id}/gate`), "取审批详情");
  const rec = card.record ?? {};
  console.log(`审批卡：评审结论 ${rec.councilVerdict || "-"}（会 #${rec.councilRunId || "-"}），要求放行 [${(rec.requiredOverrides ?? []).join(",")}]，机检错误 ${(rec.lint?.errors ?? []).length}`);
  console.log(`预估：${JSON.stringify(card.estimate ?? rec.estimate ?? rec.cost ?? null)}`);
  if (!approve) { log("未加 --approve：停在待批准，没有向上游提交任何东西。"); return; }

  const overrides = rec.requiredOverrides ?? [];
  const note = overrides.length ? `真跑：评审会 ${rec.councilVerdict || "未开"}，人工放行 ${overrides.join("、")}` : "真跑：评审通过后批准";
  log(`批准（放行 [${overrides.join(",")}]；备注「${note}」）`);
  const ap = await api("POST", `/generations/${gen.id}/approve`, { contentHash: rec.contentHash, overrides, note });
  must(ap, "批准");
  log("已批准，等 muse 出片（约 80~130 秒）…");
  const done = await waitGeneration(gen.id, 12 * 60_000, "视频");
  if (done.status !== "success") throw new Error(`视频任务 ${done.status}：${JSON.stringify(done.error ?? done.message ?? done).slice(0, 400)}`);

  fs.writeFileSync(STATE, JSON.stringify({ ...st, videoGenId: gen.id }, null, 2));
  await collect(gen.id, st, ledgerBefore);
}

/** 取产物、下载、探测、对账。 */
async function collect(genId, st, ledgerBefore) {
  const out = must(await api("GET", `/generations/${genId}/outputs/0`), "取产物");
  console.log("产物：", JSON.stringify(out));
  const url = out.mediaUrl ?? out.url;
  if (!url) throw new Error(`产物里没有地址：${JSON.stringify(out).slice(0, 300)}`);
  fs.mkdirSync(OUT_DIR, { recursive: true });
  const file = path.join(OUT_DIR, `taihang_muse_${genId}.mp4`);
  const bin = await fetch(url.startsWith("http") ? url : `${info.api}${url}`);
  if (!bin.ok) throw new Error(`下载失败 HTTP ${bin.status}`);
  fs.writeFileSync(file, Buffer.from(await bin.arrayBuffer()));
  console.log(`已存：${file}`);
  console.log("ffprobe：", JSON.stringify(probe(file)));

  const ledgerAfter = (await api("GET", "/gate/ledger")).json;
  const list = j => j.items ?? j.entries ?? [];
  console.log(`账本条数：${ledgerBefore ? list(ledgerBefore).length + " → " : ""}${list(ledgerAfter).length}`);
  console.log(`账本里本任务的记录：${JSON.stringify(list(ledgerAfter).filter(x => String(x.generationId) === String(genId)), null, 1).slice(0, 1500)}`);
  fs.writeFileSync(STATE, JSON.stringify({ ...st, videoGenId: genId, file }, null, 2));
}

try {
  if (stage === "council") await stageCouncil();
  else if (stage === "video") await stageVideo();
  else if (stage === "collect") await collect(process.argv[3], JSON.parse(fs.readFileSync(STATE, "utf8")), null);
  else throw new Error("用法：real_run.mjs council [--draft-file f] | video [--approve] | collect <任务号>");
} catch (e) {
  console.error("✖", e.message);
  process.exit(1);
}
