<script setup lang="ts">
/**
 * 【太行二开】评审会节点失败时，在失败状态层里写出**真实的原因**。
 *
 * 为什么需要它：节点上的失败文案来自生成任务，而生成域对用户统一翻成「生成失败，请稍后重试」
 * （上游 / 提供方的原话不给用户看）。评审会的具体原因（没有可评审的文字、发言模型不可用、AgentGo 令牌不对……）
 * 只写在评审记录里 —— 在这里读出来，用户才知道该改什么，而不是干等重试。
 *
 * 渲染在 `BaseNode` 的失败状态层里（`.node-status-overlay.failed`），所以不带自己的外框，样式沿用状态层。
 */
const props = defineProps<{ generationId: string }>();

const council = useCouncilStore();
const target = computed(() => ({ generationId: props.generationId }));
const run = computed(() => council.entryOf(target.value).run);

// 失败是终态：读一次最新的就够（节点上的角标可能读到过更早的状态）。
watch(() => props.generationId, (id) => {
  if (id) void council.refresh({ generationId: id });
}, { immediate: true });

const reason = computed(() => run.value?.error ?? "");
// 一轮都没开过（准备阶段就被拒）时，抽屉里也只有这句原因，不必再给入口。
const hasRounds = computed(() => (run.value?.rounds?.length ?? 0) > 0);
</script>

<template>
  <div v-if="reason" class="council-failed nodrag" data-testid="council-failed">
    <small :title="reason" data-testid="council-failed-reason">评审会：{{ reason }}</small>
    <button
      v-if="hasRounds"
      type="button"
      data-testid="council-failed-open"
      @mousedown.stop
      @click.stop="council.open(target)"
    >查看评审过程</button>
  </div>
</template>

<style scoped>
.council-failed {
  display: grid;
  justify-items: center;
  gap: 6px;
  max-width: 92%;
}
/* 颜色与宽度沿用全局的 .node-status-overlay.failed small；这里只限制行数，长原因点开抽屉看全文 */
.council-failed small {
  display: -webkit-box;
  max-width: 100%;
  overflow: hidden;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  word-break: break-word;
}
</style>
