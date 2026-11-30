// 首屏包体积对比：两份 Nuxt 静态产物（基线 vs 当前），按「静态依赖闭包」算 gzip 大小。
// 用法：node bundle_size.mjs <基线public目录> <当前public目录> [路由探针文字...]
//   · 入口闭包：index.html 里的入口脚本 / modulepreload / 样式 + 它们的静态 import（动态 import 不算首屏）
//   · 路由探针：包含该文字的 chunk 作为路由入口，算它的静态闭包（例如画布页用「等待批准」，那段文字在 utils/canvas.ts 里）
//   · 全部 chunk：总量与新增 / 变化个数（看按需加载的部分有没有跑进首屏）
import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";

const [baseDir, curDir, ...probes] = process.argv.slice(2);
if (!baseDir || !curDir) { console.log("用法：node bundle_size.mjs <基线public> <当前public> [探针文字...]"); process.exit(1); }

const gz = (buf) => zlib.gzipSync(buf, { level: 9 }).length;
const kb = (n) => (n / 1024).toFixed(1) + " KB";

function load(dir) {
  const nuxt = path.join(dir, "_nuxt");
  const files = new Map();
  for (const f of fs.readdirSync(nuxt)) {
    if (!/\.(js|css)$/.test(f)) continue;
    const buf = fs.readFileSync(path.join(nuxt, f));
    files.set(f, { buf, text: f.endsWith(".js") ? buf.toString("utf8") : "", gz: gz(buf) });
  }
  return { dir, files };
}

const STATIC_IMPORT = /(?:^|[;}\s])(?:import|export)\s*(?:[^'"()]*?from\s*)?["']\.\/([^"']+\.js)["']/g;
function staticDeps(b, name) {
  const out = [];
  const t = b.files.get(name)?.text ?? "";
  for (const m of t.matchAll(STATIC_IMPORT)) if (b.files.has(m[1])) out.push(m[1]);
  return out;
}
function closure(b, roots) {
  const seen = new Set();
  const stack = [...roots];
  while (stack.length) {
    const n = stack.pop();
    if (!n || seen.has(n) || !b.files.has(n)) continue;
    seen.add(n);
    stack.push(...staticDeps(b, n));
  }
  return seen;
}
function sum(b, set) {
  let s = 0, raw = 0;
  for (const n of set) { s += b.files.get(n).gz; raw += b.files.get(n).buf.length; }
  return { gz: s, raw, n: set.size };
}
function entryRoots(b) {
  const html = fs.readFileSync(path.join(b.dir, "index.html"), "utf8");
  const roots = new Set();
  // 只算会立刻加载的：入口脚本、modulepreload、样式。rel="prefetch"（几十个路由 chunk）是空闲时才取，不算首屏。
  for (const tag of html.match(/<(?:link|script)\b[^>]*>/g) ?? []) {
    if (/rel="prefetch"/.test(tag)) continue;
    const m = tag.match(/\/_nuxt\/([^"'\s>]+\.(?:js|css))/);
    if (m) roots.add(m[1]);
  }
  return roots;
}
function probeRoots(b, text) {
  return [...b.files].filter(([n, f]) => n.endsWith(".js") && f.text.includes(text)).map(([n]) => n);
}

const base = load(baseDir), cur = load(curDir);
const rows = [];
function report(label, setB, setC) {
  const a = sum(base, setB), c = sum(cur, setC);
  rows.push(`| ${label} | ${a.n} / ${kb(a.gz)} | ${c.n} / ${kb(c.gz)} | ${c.gz >= a.gz ? "+" : "-"}${kb(Math.abs(c.gz - a.gz))} |`);
}

report("入口闭包（首屏必载）", closure(base, entryRoots(base)), closure(cur, entryRoots(cur)));
for (const p of probes) {
  const rb = probeRoots(base, p), rc = probeRoots(cur, p);
  report(`路由「${p}」静态闭包`, closure(base, rb), closure(cur, rc));
}
report("全部 chunk（含按需加载）", new Set(base.files.keys()), new Set(cur.files.keys()));

console.log("| 范围 | 基线（个数 / gzip） | 当前（个数 / gzip） | 差 |\n|---|---|---|---|\n" + rows.join("\n"));

// 内容哈希相同的 chunk 视为未变；只在当前有的、或名字相同内容不同的算新增
const sig = (b) => new Map([...b.files].map(([n, f]) => [zlib.crc32 ? String(zlib.crc32(f.buf)) : String(f.buf.length) + ":" + f.gz, n]));
const sb = sig(base), sc = sig(cur);
const onlyCur = [...sc].filter(([k]) => !sb.has(k)).map(([, n]) => n);
console.log(`\n当前独有 / 内容有变的 chunk：${onlyCur.length} 个（基线独有 ${[...sb].filter(([k]) => !sc.has(k)).length} 个）`);
