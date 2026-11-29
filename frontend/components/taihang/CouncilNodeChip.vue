<script setup lang="ts">
/**
 * 【太行二开】评审会节点上的小角标：一句话说这场会开到哪了、是什么结论，点一下打开评审抽屉。
 *
 * 只在这个任务**有评审记录**时出现（没有记录说明还没开始，节点上本来就有「生成中」的提示）。
 * 任务在排队 / 进行时盯着记录实时更新；任务落定后读一次最终状态就不再读。
 * 任务失败时不在这里出（失败状态层会盖住它）：失败原因由 `CouncilFailedReason` 在失败状态层里说明。
 */
import { LoaderCircle, MessagesSquare } from "@lucide/vue";
import { councilStatusText, councilTone } from "~/utils/council";

const props = defineProps<{ generationId: string; status?: string }>();

const council = useCouncilStore();
const target = computed(() => ({ generationId: props.generationId }));
const run = computed(() => council.entryOf(target.value).run);
const tone = computed(() => (run.value ? councilTone(run.value) : "running"));
const active = computed(() => props.status === "queued" || props.status === "running");

// 任务在进行：盯着；落定：读一次最终状态。换了任务（重试出新任务）要重新来。
let stop: (() => void) | undefined;
watch([() => props.generationId, active] as const, ([id, on]) => {
  stop?.();
  stop = undefined;
  if (!id) return;
  if (on) stop = council.watchRun({ generationId: id });
  else void council.refresh({ generationId: id });
}, { immediate: true });
onBeforeUnmount(() => stop?.());
</script>

<template>
  <button
    v-if="run && status !== 'failed'"
    type="button"
    class="council-node-chip nodrag"
    :class="`is-${tone}`"
    title="评审会：点击查看评审过程"
    data-testid="council-chip"
    @mousedown.stop
    @click.stop="council.open(target)"
  >
    <LoaderCircle v-if="tone === 'running'" :size="13" class="spin" aria-hidden="true" />
    <MessagesSquare v-else :size="13" aria-hidden="true" />
    <span>{{ councilStatusText(run) }}</span>
  </button>
</template>

<style scoped>
.council-node-chip {
  position: absolute;
  left: 8px;
  bottom: 8px;
  z-index: 5;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: calc(100% - 16px);
  height: 22px;
  padding: 0 9px 0 7px;
  overflow: hidden;
  border: 1px solid var(--canvas-line-strong, #3a3f4a);
  border-radius: 11px;
  color: var(--cv-n92, #e5eaf3);
  background: var(--cv-n15, #1d1e1f);
  box-shadow: 0 4px 12px var(--cv-shade-38, rgb(0 0 0 / 38%));
  font-size: 11px;
  white-space: nowrap;
  cursor: pointer;
}
.council-node-chip:hover {
  border-color: var(--cv-tint-26, #5a6070);
}
.council-node-chip span {
  overflow: hidden;
  text-overflow: ellipsis;
}
.council-node-chip.is-running { color: var(--canvas-cyan, #5fd4e6); }
.council-node-chip.is-pass { color: var(--el-color-success, #67c23a); }
.council-node-chip.is-block { color: var(--el-color-warning, #e6a23c); }
.council-node-chip.is-fail,
.council-node-chip.is-cancel { color: var(--canvas-danger, #f56c6c); }
</style>
