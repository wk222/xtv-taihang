<script setup lang="ts">
/**
 * 【太行二开】已出片视频节点右上角质检角标：点开质检抽屉看 3×2 联系表、视觉打分与通过/退回。
 */
import { ScanEye } from "@lucide/vue";
import { qcChipLabel, qcChipTone } from "~/utils/qc";

const props = defineProps<{ generationId: string }>();

const qc = useQcStore();
const entry = computed(() => qc.entryOf(props.generationId));
const label = computed(() => qcChipLabel(entry.value.report));
const tone = computed(() => qcChipTone(entry.value.report));

watch(() => props.generationId, (id) => {
  if (id) void qc.refresh(id);
}, { immediate: true });
</script>

<template>
  <button
    type="button"
    class="qc-node-chip nodrag nopan"
    :class="`is-${tone}`"
    title="查看出片质检联系表与人审"
    data-testid="qc-node-chip"
    @pointerdown.stop
    @mousedown.stop
    @click.stop="qc.open(generationId)"
  >
    <ScanEye :size="13" aria-hidden="true" />
    <span>{{ label }}</span>
  </button>
</template>

<style scoped>
.qc-node-chip {
  position: absolute;
  top: 8px;
  right: 8px;
  z-index: 5;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 22px;
  padding: 0 9px 0 7px;
  border: 1px solid var(--canvas-line-strong, #3a3f4a);
  border-radius: 11px;
  color: var(--cv-n92, #e5eaf3);
  background: var(--cv-n15, #1d1e1f);
  box-shadow: 0 4px 12px var(--cv-shade-38, rgb(0 0 0 / 38%));
  font-size: 11px;
  white-space: nowrap;
  cursor: pointer;
}
.qc-node-chip:hover { border-color: var(--cv-tint-26, #5a6070); }
.qc-node-chip.is-approved,
.qc-node-chip.is-pass { color: var(--el-color-success, #67c23a); }
.qc-node-chip.is-warn { color: var(--el-color-warning, #e6a23c); }
.qc-node-chip.is-rejected,
.qc-node-chip.is-fail { color: var(--el-color-danger, #f56c6c); }
</style>
