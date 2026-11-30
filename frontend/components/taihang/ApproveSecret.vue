<script setup lang="ts">
/**
 * 【太行二开】批准口令（只有「无窗口后端 + 浏览器」用法才需要）。
 * 口令只存在这台电脑浏览器的 localStorage，之后批准 / 驳回 / 改策略 / 改设置会自动带上。
 */
import { ElButton, ElInput, ElMessage } from "element-plus";
import { readApproveSecret, writeApproveSecret } from "~/utils/approveSecret";

const typed = ref("");
const saved = ref(false);

onMounted(() => { saved.value = !!readApproveSecret(); });

function save() {
  const v = typed.value.trim();
  if (!v) { ElMessage.info("先输入口令"); return; }
  writeApproveSecret(v);
  typed.value = "";
  saved.value = true;
  ElMessage.success("口令已保存在本机浏览器");
}
function clear() {
  writeApproveSecret("");
  typed.value = "";
  saved.value = false;
  ElMessage.success("已清除");
}
</script>

<template>
  <div class="approve-secret">
    <div class="section-head">
      <div>
        <h3>批准口令</h3>
        <p>启动无窗口后端时设了环境变量 XTV_APPROVE_SECRET，才需要在这里填同一个口令；桌面版不用管。</p>
      </div>
    </div>
    <div class="row">
      <ElInput
        v-model="typed" type="password" show-password autocomplete="off" style="width: 280px"
        :placeholder="saved ? '已保存；要换才重新输入' : '输入口令'" @keyup.enter="save" />
      <ElButton type="primary" @click="save">保存</ElButton>
      <ElButton :disabled="!saved" @click="clear">清除</ElButton>
    </div>
    <small class="help">没填或填错时，批准会提示「这个操作要批准口令」。口令只在这台电脑的浏览器里，不会发给智能体。</small>
  </div>
</template>

<style scoped>
.approve-secret { max-width: 640px; margin-top: 12px; }
.row { display: flex; gap: 8px; align-items: center; margin-top: 8px; }
.help { display: block; margin-top: 4px; color: var(--portal-faint); font-size: 12px; line-height: 1.5; }
h3 { margin: 18px 0 0; font-size: 15px; }
</style>
