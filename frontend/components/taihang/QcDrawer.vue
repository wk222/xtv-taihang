<script setup lang="ts">
/**
 * 【太行二开】出片后质检与人工复核抽屉（缺口 A，S6 / S7）。
 */
import { Check, Copy, LoaderCircle, RefreshCw, RotateCcw, X } from "@lucide/vue";
import { ElMessage } from "element-plus";
import { qcDurationText } from "~/utils/qc";

const qc = useQcStore();
const generationId = computed(() => qc.openGenerationId);
const entry = computed(() => qc.entryOf(generationId.value));
const records = computed(() => entry.value.report?.records ?? []);

// 联系表是受保护媒体（/media/{id} 要 Bearer + X-Workspace-Id）：fetch 成 blob 转 object URL，
// 不能 <img src> 直链（401），也不能把 base64 塞回接口（那是这次重构要消灭的事）。
const sheets = useAuthenticatedMedia();

const activeIdx = ref(0);
const note = ref("");

watch(records, (list) => {
  if (!list.length) return;
  const rec = list.find(r => r.recommended) ?? list[0];
  activeIdx.value = rec.outputIndex;
  note.value = rec.humanNote || "";
  void sheets.loadAll(list
    .filter(r => r.sheetMediaId && r.sheetMediaId !== "0")
    .map(r => ({ key: String(r.outputIndex), url: `/media/${r.sheetMediaId}` })));
}, { immediate: true });

const active = computed(() => records.value.find(r => r.outputIndex === activeIdx.value) ?? records.value[0]);

// urls 是 composable 里的嵌套 ref，模板里不会自动解包；脚本里包好给模板用。
function sheetUrl(idx: number): string | undefined {
  return sheets.urls.value[String(idx)];
}

function pickCandidate(idx: number) {
  activeIdx.value = idx;
  const found = records.value.find(r => r.outputIndex === idx);
  note.value = found?.humanNote || "";
}

async function copyHint() {
  if (!entry.value.retryHint) return;
  try {
    await navigator.clipboard.writeText(entry.value.retryHint);
    ElMessage.success("已复制退回修改建议，可直接粘贴回提示词或对话");
  } catch {
    ElMessage.warning("复制失败，请手动选中复制");
  }
}
</script>

<template>
  <Teleport to="body">
    <div v-if="generationId" class="qc-backdrop" @click.self="qc.close()">
      <aside class="qc-drawer" role="dialog" aria-label="出片质检与人审" data-testid="qc-drawer">
        <header class="qc-header">
          <div>
            <strong>出片后质检（#{{ generationId }}）</strong>
            <small>抽帧联系表 · 物理机检 · 视觉评分 · 人工裁决</small>
          </div>
          <div class="qc-head-actions">
            <button type="button" class="qc-btn" :disabled="entry.inspecting" @click="qc.inspect(generationId)">
              <LoaderCircle v-if="entry.inspecting" :size="14" class="spin" />
              <RefreshCw v-else :size="14" />
              {{ records.length ? "重新质检" : "运行抽帧质检" }}
            </button>
            <button type="button" class="qc-close" aria-label="关闭" @click="qc.close()"><X :size="16" /></button>
          </div>
        </header>

        <div class="qc-body">
          <p v-if="entry.error" class="qc-error">{{ entry.error }}</p>

          <div v-if="entry.loading || entry.inspecting" class="qc-empty">
            <LoaderCircle :size="20" class="spin" />
            <span>{{ entry.inspecting ? "正在用 ffbin 抽帧并做视觉质检…" : "加载质检记录…" }}</span>
          </div>

          <div v-else-if="!records.length" class="qc-empty">
            <p>该成片尚未运行产后质检。</p>
            <button type="button" class="qc-primary" @click="qc.inspect(generationId)">立即抽帧并质检</button>
          </div>

          <template v-else-if="active">
            <div v-if="records.length > 1" class="qc-tabs">
              <button
                v-for="r in records"
                :key="r.outputIndex"
                type="button"
                :class="{ active: r.outputIndex === active.outputIndex }"
                @click="pickCandidate(r.outputIndex)"
              >
                候选 #{{ r.outputIndex + 1 }}
                <em v-if="r.recommended">推荐</em>
                <span v-if="r.visionScore > 0">{{ r.visionScore }}分</span>
              </button>
            </div>

            <section class="qc-sheet-box">
              <img v-if="sheetUrl(active.outputIndex)" :src="sheetUrl(active.outputIndex)" alt="3×2 抽帧联系表">
              <p v-else class="qc-muted">无联系表图像</p>
            </section>

            <section class="qc-card">
              <div class="qc-row">
                <span>物理机检</span>
                <strong :class="active.machineOk ? 'ok' : 'bad'">{{ active.machineOk ? "通过" : "异常" }}</strong>
                <small>{{ active.probeWidth }}×{{ active.probeHeight }} · {{ qcDurationText(active.probeDurationMs) }}</small>
              </div>
              <ul v-if="active.machineIssues.length" class="qc-issues">
                <li v-for="mi in active.machineIssues" :key="mi.code">[{{ mi.code }}] {{ mi.message }}</li>
              </ul>
            </section>

            <section class="qc-card">
              <div class="qc-row">
                <span>视觉审片</span>
                <strong>{{ active.visionScore > 0 ? `${active.visionScore} / 10` : active.visionVerdict || "未评分" }}</strong>
                <small>{{ active.visionSummary }}</small>
              </div>
              <ul v-if="active.visionIssues.length" class="qc-issues">
                <li v-for="(vi, i) in active.visionIssues" :key="i">{{ vi }}</li>
              </ul>
            </section>

            <section class="qc-card">
              <div class="qc-row">
                <span>人工审片结论</span>
                <strong>{{ active.humanDecision === "approved" ? "已通过（可用）" : active.humanDecision === "rejected" ? "已退回重改" : "待裁决" }}</strong>
              </div>
              <textarea v-model="note" rows="2" class="qc-note" placeholder="通过备注，或退回原因（如：人物脚步悬空、出现无关路人…）" />
              <div class="qc-actions">
                <button type="button" class="qc-approve" :disabled="entry.deciding" @click="qc.decide(generationId, 'approve', active.outputIndex, note)">
                  <Check :size="14" />通过（选用此版）
                </button>
                <button type="button" class="qc-reject" :disabled="entry.deciding" @click="qc.decide(generationId, 'reject', active.outputIndex, note)">
                  <RotateCcw :size="14" />退回重改
                </button>
              </div>
              <div v-if="entry.retryHint" class="qc-retry-hint">
                <p>{{ entry.retryHint }}</p>
                <button type="button" class="qc-btn" @click="copyHint"><Copy :size="13" />复制修改建议</button>
              </div>
            </section>
          </template>
        </div>
      </aside>
    </div>
  </Teleport>
</template>

<style scoped>
.qc-backdrop { position: fixed; inset: 0; z-index: 2100; display: flex; justify-content: flex-end; background: rgb(0 0 0 / 48%); }
.qc-drawer { width: min(520px, 94vw); height: 100%; display: flex; flex-direction: column; background: var(--el-bg-color-overlay, #181a1f); color: var(--el-text-color-primary, #e5eaf3); border-left: 1px solid var(--el-border-color, #36383f); }
.qc-header { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 14px 16px; border-bottom: 1px solid var(--el-border-color-lighter, #2d2f36); }
.qc-header small { display: block; margin-top: 2px; color: var(--el-text-color-secondary, #9da3ae); font-size: 11px; }
.qc-head-actions { display: flex; align-items: center; gap: 8px; }
.qc-body { flex: 1; overflow: auto; padding: 14px 16px; display: flex; flex-direction: column; gap: 12px; }
.qc-body > * { flex-shrink: 0; }
.qc-btn, .qc-primary, .qc-approve, .qc-reject { display: inline-flex; align-items: center; gap: 6px; height: 30px; padding: 0 12px; border-radius: 6px; border: 1px solid var(--el-border-color, #3a3d45); background: var(--el-fill-color, #25272e); color: inherit; font-size: 12px; cursor: pointer; }
.qc-primary { border-color: var(--canvas-cyan, #5fd4e6); color: var(--canvas-cyan, #5fd4e6); }
.qc-approve { border-color: var(--el-color-success, #67c23a); color: #0b1b06; background: var(--el-color-success, #67c23a); font-weight: 600; }
.qc-reject { border-color: var(--el-color-danger, #f56c6c); color: var(--el-color-danger, #f56c6c); }
.qc-close { width: 28px; height: 28px; display: grid; place-items: center; border: 0; border-radius: 6px; background: transparent; color: inherit; cursor: pointer; }
.qc-tabs { display: flex; flex-wrap: wrap; gap: 6px; }
.qc-tabs button { display: inline-flex; align-items: center; gap: 5px; height: 28px; padding: 0 10px; border-radius: 6px; border: 1px solid var(--el-border-color, #3a3d45); background: transparent; color: inherit; font-size: 12px; cursor: pointer; }
.qc-tabs button.active { border-color: var(--canvas-cyan, #5fd4e6); background: rgb(95 212 230 / 12%); }
.qc-tabs em { font-style: normal; padding: 1px 5px; border-radius: 4px; background: var(--el-color-success, #67c23a); color: #091605; font-size: 10px; font-weight: 600; }
.qc-sheet-box { border: 1px solid var(--el-border-color-lighter, #2d2f36); border-radius: 8px; overflow: hidden; background: #0e1014; }
.qc-sheet-box img { width: 100%; max-height: 380px; object-fit: contain; display: block; }
.qc-card { padding: 10px 12px; border: 1px solid var(--el-border-color-lighter, #2d2f36); border-radius: 8px; display: grid; gap: 8px; }
.qc-row { display: flex; flex-wrap: wrap; align-items: baseline; gap: 8px; font-size: 12px; }
.qc-row strong.ok { color: var(--el-color-success, #67c23a); }
.qc-row strong.bad { color: var(--el-color-danger, #f56c6c); }
.qc-row small { color: var(--el-text-color-secondary, #9da3ae); }
.qc-issues { margin: 0; padding-left: 16px; color: var(--el-color-warning, #e6a23c); font-size: 12px; display: grid; gap: 4px; }
.qc-note { width: 100%; box-sizing: border-box; padding: 8px; border-radius: 6px; border: 1px solid var(--el-border-color, #3a3d45); background: var(--el-bg-color, #121418); color: inherit; font: inherit; font-size: 12px; resize: vertical; }
.qc-actions { display: flex; gap: 8px; }
.qc-retry-hint { padding: 8px 10px; border-radius: 6px; background: rgb(230 162 60 / 12%); font-size: 12px; display: grid; gap: 6px; }
.qc-retry-hint p { margin: 0; }
.qc-empty { padding: 36px 12px; display: grid; justify-items: center; gap: 10px; color: var(--el-text-color-secondary, #9da3ae); font-size: 13px; }
.qc-error { margin: 0; padding: 8px 10px; border-radius: 6px; background: rgb(245 108 108 / 15%); color: var(--el-color-danger, #f56c6c); font-size: 12px; }
</style>
