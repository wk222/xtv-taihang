<script setup lang="ts">
/**
 * 【太行二开】设置 → 付费闸门：每个模型的批准策略（批准 / 单价 / 是否要先过评审会）。
 * 每行单独保存：改一行不动别的行；「恢复默认」= 删掉这条策略。
 */
import { ElButton, ElInputNumber, ElMessage, ElOption, ElSelect, ElSwitch, ElTable, ElTableColumn, ElTag } from "element-plus";
import {
  DOMAIN_LABELS, POLICY_MODE_LABELS, buildPolicyRows, defaultBehaviorText, needsApproval, policyBody, policyDirty
} from "~/utils/gateSettings";
import type { GatePolicyDto, ModelLite, PolicyMode, PolicyRow } from "~/utils/gateSettings";

const props = defineProps<{ models: ModelLite[]; policies: GatePolicyDto[] }>();
const emit = defineEmits<{ (e: "reload"): void }>();

const rows = ref<PolicyRow[]>([]);
const busy = ref("");
const showAll = ref(false);

watch(() => [props.models, props.policies], () => {
  rows.value = buildPolicyRows(props.models, props.policies);
}, { immediate: true, deep: true });

const shown = computed(() => rows.value.filter(r => showAll.value || r.enabled || r.saved));
const hiddenCount = computed(() => rows.value.length - shown.value.length);
const savedOf = (code: string) => props.policies.find(p => p.modelCode === code);
const dirty = (r: PolicyRow) => policyDirty(r, savedOf(r.code));
const modes = Object.entries(POLICY_MODE_LABELS) as [PolicyMode, string][];

async function save(row: PolicyRow) {
  busy.value = row.code;
  try {
    await useApi()(`/gate/policies/${encodeURIComponent(row.code)}`, { method: "PUT", body: policyBody(row) });
    ElMessage.success(`「${row.name}」的策略已保存`);
    emit("reload");
  } catch (e) {
    ElMessage.error((e as { message?: string }).message || "保存失败");
  } finally {
    busy.value = "";
  }
}

async function reset(row: PolicyRow) {
  busy.value = row.code;
  try {
    await useApi()(`/gate/policies/${encodeURIComponent(row.code)}`, { method: "DELETE" });
    ElMessage.success(`「${row.name}」已恢复默认`);
    emit("reload");
  } catch (e) {
    ElMessage.error((e as { message?: string }).message || "操作失败");
  } finally {
    busy.value = "";
  }
}
</script>

<template>
  <div class="policy-table">
    <ElTable :data="shown" size="small" row-key="code" empty-text="没有启用的模型：先到「模型与厂商」启用，或点下面展开停用的模型">
      <ElTableColumn label="模型" min-width="180">
        <template #default="{ row }">
          <div>{{ row.name }} <ElTag v-if="row.domain" size="small" effect="plain">{{ DOMAIN_LABELS[row.domain] ?? row.domain }}</ElTag>
            <ElTag v-if="!row.enabled" size="small" type="info" effect="plain">{{ row.domain ? "停用" : "已不在目录" }}</ElTag></div>
          <code class="cell-sub">{{ row.code }}</code>
        </template>
      </ElTableColumn>
      <ElTableColumn label="提交前要批准吗" width="190">
        <template #default="{ row }">
          <ElSelect v-model="row.mode" size="small" style="width: 130px">
            <ElOption v-for="[value, label] in modes" :key="value" :value="value" :label="label" />
          </ElSelect>
          <small class="cell-note" :class="{ strong: needsApproval(row) }">
            {{ row.mode === "default" ? defaultBehaviorText(row.domain) : needsApproval(row) ? "要批准" : "不拦" }}
          </small>
        </template>
      </ElTableColumn>
      <ElTableColumn label="单价（元 / 计价单位）" width="190">
        <template #default="{ row }">
          <ElInputNumber v-model="row.yuan" :min="0" :max="1000000" :step="0.1" :precision="2" size="small" controls-position="right" style="width: 120px" />
          <small class="cell-note">0 = 不估价（免费通道）</small>
        </template>
      </ElTableColumn>
      <ElTableColumn label="先过评审会" width="110">
        <template #default="{ row }"><ElSwitch v-model="row.requireCouncil" /></template>
      </ElTableColumn>
      <ElTableColumn label="操作" width="160">
        <template #default="{ row }">
          <ElButton size="small" type="primary" :disabled="!dirty(row)" :loading="busy === row.code" @click="save(row)">保存</ElButton>
          <ElButton size="small" link :disabled="!row.saved || busy === row.code" @click="reset(row)">恢复默认</ElButton>
        </template>
      </ElTableColumn>
    </ElTable>
    <p v-if="hiddenCount > 0 || showAll" class="policy-more">
      <button type="button" class="portal-link-button" @click="showAll = !showAll">
        {{ showAll ? "只看启用的与已设置的" : `另有 ${hiddenCount} 个停用的模型，点此显示` }}
      </button>
    </p>
  </div>
</template>

<style scoped>
.cell-sub { display: block; color: var(--portal-faint); font-size: 11px; }
.cell-note { display: block; margin-top: 2px; color: var(--portal-faint); font-size: 11px; }
.cell-note.strong { color: var(--portal-warning, #b7791f); }
.policy-more { margin-top: 8px; font-size: 12px; }
</style>
