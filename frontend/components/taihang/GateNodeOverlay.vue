<script setup lang="ts">
/**
 * 【太行二开】画布节点上的「等待批准」状态层（替代上游的转圈 / 取消）。
 *
 * 任务已受理、积分已扣，但还没提交给上游：这里不转圈（不是在跑），不计时（没有死线），
 * 只告诉用户「预计花多少、什么时候自动取消」，并给两个出口：去批准、或者取消这次。
 */
import { ElMessage } from "element-plus";
import { ShieldCheck } from "@lucide/vue";
import { gateErrorText, gateFormatFen, gateRemainingText } from "~/utils/gate";

const props = defineProps<{ generationId?: string }>();

const gate = useGateStore();
const record = computed(() => (props.generationId ? gate.records[props.generationId] : undefined));

// 剩余时间要走字，但没必要每秒：半分钟一刷足够。
const now = ref(Date.now());
let timer: ReturnType<typeof setInterval> | undefined;
onMounted(() => {
  timer = setInterval(() => { now.value = Date.now(); }, 30_000);
});
onBeforeUnmount(() => clearInterval(timer));

// 金额不在节点数据里：用到时读一次（待批准列表轮询也会顺带把它填进缓存）。
watch(() => props.generationId, (id) => {
  if (id) void gate.ensureRecord(id);
}, { immediate: true });

const detail = computed(() => {
  const item = record.value;
  if (!item) return "确认后才会提交";
  const parts = [`预计 ${gateFormatFen(item.estFen)}`];
  const remaining = gateRemainingText(item.expiresAt, now.value);
  if (remaining) parts.push(remaining);
  return parts.join(" · ");
});

const busy = ref(false);

function review() {
  if (props.generationId) gate.open(props.generationId);
}

async function cancel() {
  if (!props.generationId || busy.value) return;
  busy.value = true;
  try {
    await gate.reject(props.generationId);
    ElMessage.success("已取消，这次不会提交");
  } catch (cause) {
    ElMessage.error(gateErrorText(cause, "取消失败"));
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <div class="node-status-overlay gate-awaiting nodrag" role="status" data-testid="gate-node-overlay">
    <ShieldCheck :size="22" class="gate-awaiting-icon" aria-hidden="true" />
    <strong>等待批准</strong>
    <small>{{ detail }}</small>
    <div class="gate-awaiting-actions">
      <button type="button" class="primary" data-testid="gate-node-review" :disabled="!generationId" @click.stop="review">查看并批准</button>
      <button type="button" data-testid="gate-node-cancel" :disabled="!generationId || busy" @click.stop="cancel">取消</button>
    </div>
  </div>
</template>

<style scoped>
/* 盖满节点的状态层沿用画布的 .node-status-overlay（全局样式）；这里只补不透明底与按钮排布。 */
.gate-awaiting {
  /* 不透明：节点没有产物时底下有「尝试：…」的快捷入口，半透明会叠在一起（同 .node-preview-empty.is-busy 的处理）。 */
  background: var(--cv-n06, #0d1016);
  padding: 10px;
  text-align: center;
}
.gate-awaiting small {
  color: var(--canvas-cyan, #5fd4e6);
}
.gate-awaiting-icon {
  color: var(--el-color-warning, #e6a23c);
}
.gate-awaiting-actions {
  display: flex;
  gap: 8px;
  margin-top: 2px;
}
.gate-awaiting-actions button.primary {
  border-color: var(--el-color-warning, #e6a23c);
  color: #1b1405;
  background: var(--el-color-warning, #e6a23c);
  font-weight: 600;
}
.gate-awaiting-actions button:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
</style>
