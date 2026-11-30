<script setup lang="ts">
/**
 * 【太行二开】全站的「待批准」徽标 + 下拉列表（挂在 app.vue，每个页面都在）。
 *
 * 画布节点上的「等待批准」只在打开那张画布时看得到；任务可能来自别的画布、整图运行或 Agent，
 * 所以需要一个不依赖页面的入口：有任务在等批准才出现，点开是列表，点一行进审批对话框。
 */
import { ChevronDown, ShieldAlert } from "@lucide/vue";
import {
  gateFormatBudget, gateFormatFen, gateFormatSpend, gatePromptPreview, gateRecordTitle, gateRemainingText, gateSpecText
} from "~/utils/gate";

// 审批对话框由这里挂载（全站只有这一个）：有任务要审批时才下载，徽标本身不显示（0 个待批准）时它也要能打开
// —— 例如受理时撞上「同内容在等批准」，直接弹出那个任务的审批。
const GateApproveDialog = defineAsyncComponent(() => import("./GateApproveDialog.vue"));
// 评审抽屉同理（全站只有这一个）：节点角标、失败提示、审批卡上的「查看评审过程」都是 `council.open(...)`，打开时才下载。
const CouncilDrawer = defineAsyncComponent(() => import("./CouncilDrawer.vue"));
const QcDrawer = defineAsyncComponent(() => import("./QcDrawer.vue"));

const gate = useGateStore();
const council = useCouncilStore();
const qc = useQcStore();
const count = computed(() => gate.pending.length);
const summary = computed(() => gate.summary);

const open = ref(false);
const root = ref<HTMLElement | null>(null);
const now = ref(Date.now());

let stopWatching: (() => void) | undefined;
let tick: ReturnType<typeof setInterval> | undefined;

function onPointerDown(event: PointerEvent) {
  if (open.value && root.value && event.target instanceof Node && !root.value.contains(event.target)) open.value = false;
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === "Escape") open.value = false;
}

onMounted(() => {
  stopWatching = gate.watchPending();
  tick = setInterval(() => { now.value = Date.now(); }, 30_000);
  window.addEventListener("pointerdown", onPointerDown);
  window.addEventListener("keydown", onKeydown);
});

onBeforeUnmount(() => {
  stopWatching?.();
  clearInterval(tick);
  window.removeEventListener("pointerdown", onPointerDown);
  window.removeEventListener("keydown", onKeydown);
});

// 列表空了（都批完了）自动收起：留着一个空面板没有意义。
watch(count, (value) => {
  if (value === 0) open.value = false;
});

const pillText = computed(() => {
  const fen = summary.value?.pendingFen ?? 0;
  return fen > 0 ? `${count.value} 个任务待批准 · ${gateFormatFen(fen)}` : `${count.value} 个任务待批准`;
});

function review(generationId: string) {
  open.value = false;
  gate.open(generationId);
}
</script>

<template>
  <div v-if="count > 0" ref="root" class="gate-badge" data-testid="gate-badge">
    <button type="button" class="gate-badge-pill" :aria-expanded="open" data-testid="gate-badge-pill" @click="open = !open">
      <ShieldAlert :size="15" aria-hidden="true" />
      <span>{{ pillText }}</span>
      <ChevronDown :size="14" aria-hidden="true" :class="{ flipped: open }" />
    </button>
    <section v-if="open" class="gate-badge-panel" role="dialog" aria-label="待批准的生成任务" data-testid="gate-badge-panel">
      <header>
        <strong>待批准</strong>
        <small v-if="summary">
          今日已批准 {{ summary.todayApprovedCount }} 个 · {{ gateFormatSpend(summary.todayApprovedFen) }}
          · 预算 {{ gateFormatBudget(summary.dailyBudgetFen) }}
        </small>
      </header>
      <ul>
        <li v-for="item in gate.pending" :key="item.generationId" data-testid="gate-badge-item">
          <div class="gate-badge-main">
            <b>{{ gateRecordTitle(item) }}</b>
            <p>{{ gatePromptPreview(item.effectivePrompt) || "（没有提示词）" }}</p>
            <small>
              预计 {{ gateFormatFen(item.estFen) }}
              <template v-if="gateSpecText(item.spec, item.resultType)"> · <span data-testid="gate-badge-spec">{{ gateSpecText(item.spec, item.resultType) }}</span></template>
              <template v-if="gateRemainingText(item.expiresAt, now)"> · {{ gateRemainingText(item.expiresAt, now) }}</template>
              <template v-if="item.requiredOverrides.length > 0"> · <em>需要放行确认</em></template>
            </small>
          </div>
          <button type="button" data-testid="gate-badge-review" @click="review(item.generationId)">查看并批准</button>
        </li>
      </ul>
    </section>
  </div>
  <GateApproveDialog v-if="gate.dialogId" />
  <CouncilDrawer v-if="council.openTarget" />
  <QcDrawer v-if="qc.openGenerationId" />
</template>

<style scoped>
.gate-badge {
  position: fixed;
  top: 10px;
  left: 50%;
  z-index: 1900; /* 低于 Element Plus 的对话框（2000+），高于画布与侧栏 */
  transform: translateX(-50%);
  font-size: 12px;
}
.gate-badge-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 28px;
  padding: 0 12px;
  border: 1px solid var(--el-color-warning, #e6a23c);
  border-radius: 14px;
  color: var(--el-color-warning, #e6a23c);
  background: var(--el-bg-color-overlay, #1d1e1f);
  box-shadow: 0 2px 10px rgb(0 0 0 / 28%);
  font-size: 12px;
  cursor: pointer;
}
.gate-badge-pill:hover {
  background: var(--el-fill-color, #262727);
}
.gate-badge-pill .flipped {
  transform: rotate(180deg);
}
.gate-badge-panel {
  position: absolute;
  top: 34px;
  left: 50%;
  width: min(460px, 92vw);
  max-height: min(60vh, 520px);
  overflow: auto;
  transform: translateX(-50%);
  border: 1px solid var(--el-border-color, #4c4d4f);
  border-radius: 8px;
  color: var(--el-text-color-primary, #e5eaf3);
  background: var(--el-bg-color-overlay, #1d1e1f);
  box-shadow: 0 8px 28px rgb(0 0 0 / 40%);
}
.gate-badge-panel header {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 10px 12px 8px;
  border-bottom: 1px solid var(--el-border-color-lighter, #363637);
}
.gate-badge-panel header small {
  color: var(--el-text-color-secondary, #a3a6ad);
}
.gate-badge-panel ul {
  margin: 0;
  padding: 0;
  list-style: none;
}
.gate-badge-panel li {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  border-bottom: 1px solid var(--el-border-color-extra-light, #2b2b2c);
}
.gate-badge-panel li:last-child {
  border-bottom: 0;
}
.gate-badge-main {
  flex: 1;
  min-width: 0;
}
.gate-badge-main p {
  margin: 3px 0;
  overflow: hidden;
  color: var(--el-text-color-regular, #cfd3dc);
  text-overflow: ellipsis;
  white-space: nowrap;
}
.gate-badge-main small {
  color: var(--el-text-color-secondary, #a3a6ad);
}
.gate-badge-main em {
  color: var(--el-color-danger, #f56c6c);
  font-style: normal;
}
.gate-badge-panel li button {
  flex: none;
  height: 28px;
  padding: 0 10px;
  border: 1px solid var(--el-color-warning, #e6a23c);
  border-radius: 6px;
  color: #1b1405;
  background: var(--el-color-warning, #e6a23c);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}
</style>
