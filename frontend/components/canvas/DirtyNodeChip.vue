<script setup lang="ts">
/**
 * 「上游已更新」徽标（CANVAS_SOTA_ROADMAP 第 1 步·脏标记传播）：
 * 上游祖先在最后生成之后重生成或改过参数，本节点的产出不再反映当前输入。
 * 重新生成后自动消失。摆右下角——右上角是质检/评审会角标的地盘。
 */
import { TriangleAlert } from "@lucide/vue";
</script>

<template>
  <span
    class="dirty-node-chip nodrag nopan"
    title="上游节点已更新：本节点的产出基于旧输入，重新生成以同步"
    data-testid="dirty-node-chip"
    @pointerdown.stop
    @mousedown.stop
  >
    <TriangleAlert :size="12" aria-hidden="true" />
    <span>上游已更新</span>
  </span>
</template>

<style scoped>
.dirty-node-chip {
  position: absolute;
  bottom: 8px;
  right: 8px;
  z-index: 5;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 20px;
  padding: 0 8px 0 6px;
  border: 1px solid var(--el-color-warning, #e6a23c);
  border-radius: 10px;
  color: var(--el-color-warning, #e6a23c);
  background: var(--cv-n15, #1d1e1f);
  box-shadow: 0 4px 12px var(--cv-shade-38, rgb(0 0 0 / 38%));
  font-size: 11px;
  white-space: nowrap;
  pointer-events: none;
}
</style>
