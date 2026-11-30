<script setup lang="ts">
/**
 * 【太行二开】设置 → 付费闸门与评审会：
 *  ① 闸门总开关、日预算、过期；② 每个模型的批准策略与单价；③ 评审会（谁发言、几轮、哪些角色、机检严重度）；
 *  ④ AgentGo 网关地址与令牌。
 *
 * ⚠️ 只提交改过的键；令牌读回来只是掩码，**从不写回**：输入框留空 = 不改，要换才键入，要删点「清除」。
 * ⚠️ 日预算按「元」存（设置键），模型单价按「分 / 计价单位」存（策略），界面都显示元。
 */
import { ElButton, ElCheckbox, ElCheckboxGroup, ElForm, ElFormItem, ElInput, ElInputNumber, ElMessage, ElOption, ElSelect, ElSwitch } from "element-plus";
import { COUNCIL_MODEL_CODE } from "~/utils/councilModel";
import { ALL_CRITICS, changedSettings, criticsFromSetting, criticsToSetting, secretStatus } from "~/utils/gateSettings";
import type { GatePolicyDto, ModelLite } from "~/utils/gateSettings";

type SettingItem = { key: string; kind: string; value: unknown; min?: number; max?: number };
type SettingsResp = { items: SettingItem[] };
type GateConfig = { policies: GatePolicyDto[] };

const KEYS = [
  "gate.enabled", "gate.daily_budget_yuan", "gate.expire_hours",
  "council.model", "council.rounds", "council.critics", "council.max_parallel", "council.lint_mode",
  "council.agentgo_url", "council.agentgo_token"
] as const;
const TOKEN_KEY = "council.agentgo_token";

const api = useApi();
const items = ref<SettingItem[]>([]);
const form = reactive<Record<string, unknown>>({});
const critics = ref<string[]>([...ALL_CRITICS]);
const tokenTyped = ref("");
const tokenClear = ref(false);
const models = ref<ModelLite[]>([]);
const policies = ref<GatePolicyDto[]>([]);
const saving = ref(false);
const loadError = ref("");

const meta = (key: string) => items.value.find(i => i.key === key);
const textModels = computed(() => models.value.filter(m => m.domain === "text" && m.status === "enabled" && m.code !== COUNCIL_MODEL_CODE));
const tokenState = computed(() => (tokenClear.value ? "保存后清除" : secretStatus(meta(TOKEN_KEY)?.value)));
const usingAgentGo = computed(() => form["council.model"] === "agentgo");
// el-select 把空串当「没选」显示成占位符；设置里「自动」就是空串，中间用一个占位值换一下
const AUTO = "__auto__";
const speaker = computed({
  get: () => (form["council.model"] ? String(form["council.model"]) : AUTO),
  set: (v: string) => { form["council.model"] = v === AUTO ? "" : v; }
});

function applySettings(list: SettingItem[]) {
  items.value = list;
  for (const it of list) form[it.key] = it.value;
  critics.value = criticsFromSetting(form["council.critics"]);
  tokenTyped.value = "";
  tokenClear.value = false;
}

async function loadPolicies() {
  const [cfg, ms] = await Promise.all([api<GateConfig>("/gate/config"), api<Array<Record<string, unknown>>>("/admin/models/")]);
  policies.value = cfg.policies ?? [];
  models.value = (ms ?? []).map(m => ({
    code: String(m.code ?? ""), name: String(m.name ?? ""), domain: String(m.domain ?? ""), status: String(m.status ?? "")
  }));
}

async function load() {
  loadError.value = "";
  try {
    const [s] = await Promise.all([api<SettingsResp>("/settings"), loadPolicies()]);
    applySettings(s.items);
  } catch (e) {
    loadError.value = (e as { message?: string }).message || "加载失败";
  }
}

async function save() {
  form["council.critics"] = criticsToSetting(critics.value);
  const body = changedSettings(items.value, form, KEYS, [{ key: TOKEN_KEY, typed: tokenTyped.value, clear: tokenClear.value }]);
  if (!Object.keys(body).length) {
    ElMessage.info("没有改动");
    return;
  }
  saving.value = true;
  try {
    const resp = await api<SettingsResp>("/settings", { method: "PUT", body });
    applySettings(resp.items);
    ElMessage.success("已保存");
  } catch (e) {
    ElMessage.error((e as { message?: string }).message || "保存失败");
  } finally {
    saving.value = false;
  }
}

onMounted(() => { void load(); });
</script>

<template>
  <div class="settings-panel">
    <div class="section-head"><div><h2>付费闸门与评审会</h2><p>视频提交前先过人工批准；批准前还可以先开一场评审会改好提示词</p></div></div>
    <p v-if="loadError" class="settings-error">{{ loadError }} <button type="button" class="portal-link-button" @click="load">重试</button></p>

    <ElForm label-position="top" class="settings-form">
      <div class="section-head"><div><h3>闸门</h3></div></div>
      <ElFormItem label="启用付费闸门">
        <ElSwitch v-model="form['gate.enabled'] as boolean" />
        <small class="settings-help">关掉之后所有生成直接提交，不再等批准。只有全部走免费通道时才建议关。</small>
      </ElFormItem>
      <ElFormItem label="每日预算（元）">
        <ElInputNumber v-model="form['gate.daily_budget_yuan'] as number" :min="meta('gate.daily_budget_yuan')?.min ?? 0" :max="meta('gate.daily_budget_yuan')?.max ?? 1000000" />
        <small class="settings-help">今天已批准的估价合计加上这一笔超过它，就不让批准。0 = 不限。</small>
      </ElFormItem>
      <ElFormItem label="等待批准多久后过期（小时）">
        <ElInputNumber v-model="form['gate.expire_hours'] as number" :min="meta('gate.expire_hours')?.min ?? 1" :max="meta('gate.expire_hours')?.max ?? 720" />
        <small class="settings-help">过期的任务自动取消，不会再被提交。</small>
      </ElFormItem>
    </ElForm>

    <TaihangApproveSecret />

    <div class="section-head"><div><h3>各模型的批准策略</h3><p>视频默认要批准；免费通道选「免批准」并把单价填 0；图片 / 文本 / 音频想管的选「一定要批准」</p></div></div>
    <TaihangGatePolicyTable :models="models" :policies="policies" @reload="loadPolicies" />

    <ElForm label-position="top" class="settings-form">
      <div class="section-head"><div><h3>评审会</h3></div></div>
      <ElFormItem label="谁来发言">
        <ElSelect v-model="speaker" style="width: 280px">
          <ElOption :value="AUTO" label="自动（第一个可用的文本模型）" />
          <ElOption value="agentgo" label="AgentGo（会话里的智能体）" />
          <ElOption v-for="m in textModels" :key="m.code" :value="m.code" :label="`${m.name}（${m.code}）`" />
        </ElSelect>
        <small class="settings-help">编剧、导演、修改员都由它发言；选 AgentGo 时要在下面填网关地址。</small>
      </ElFormItem>
      <ElFormItem label="最多几轮">
        <ElInputNumber v-model="form['council.rounds'] as number" :min="meta('council.rounds')?.min ?? 1" :max="meta('council.rounds')?.max ?? 5" />
        <small class="settings-help">每轮：评审提意见 → 修改员改稿。用完轮数还没通过，批准时需要你明确放行。</small>
      </ElFormItem>
      <ElFormItem label="评审角色">
        <ElCheckboxGroup v-model="critics">
          <ElCheckbox v-for="c in ALL_CRITICS" :key="c" :value="c" :disabled="critics.length === 1 && critics.includes(c)">{{ c }}</ElCheckbox>
        </ElCheckboxGroup>
      </ElFormItem>
      <ElFormItem label="同时发言的评审数">
        <ElInputNumber v-model="form['council.max_parallel'] as number" :min="meta('council.max_parallel')?.min ?? 1" :max="meta('council.max_parallel')?.max ?? 4" />
        <small class="settings-help">模型有限流时调小。</small>
      </ElFormItem>
      <ElFormItem label="机器预检的严厉程度">
        <ElSelect v-model="form['council.lint_mode'] as string" style="width: 280px">
          <ElOption value="enforce" label="严格：命中就算错误，批准时要明确放行" />
          <ElOption value="warn" label="宽松：只给警告" />
          <ElOption value="off" label="关闭：不预检" />
        </ElSelect>
      </ElFormItem>

      <div class="section-head"><div><h3>AgentGo</h3><p>只有「谁来发言」选了 AgentGo 才会用到<span v-if="usingAgentGo">（当前已选用）</span></p></div></div>
      <ElFormItem label="网关地址">
        <ElInput v-model="form['council.agentgo_url'] as string" placeholder="http://127.0.0.1:8787" clearable />
      </ElFormItem>
      <ElFormItem label="访问令牌">
        <ElInput v-model="tokenTyped" type="password" show-password autocomplete="off" :disabled="tokenClear" :placeholder="`${tokenState}；留空 = 不修改`" />
        <ElCheckbox v-model="tokenClear" class="token-clear">清除已保存的令牌</ElCheckbox>
        <small class="settings-help">令牌保存后只显示尾号，不会再回显完整值。</small>
      </ElFormItem>

      <ElButton type="primary" :loading="saving" @click="save">保存</ElButton>
    </ElForm>
  </div>
</template>

<style scoped>
.settings-form { max-width: 640px; margin-top: 12px; }
.settings-help { display: block; width: 100%; margin-top: 4px; color: var(--portal-faint); font-size: 12px; line-height: 1.5; }
.settings-error { color: var(--portal-danger); font-size: 13px; }
.token-clear { margin-top: 6px; }
h3 { margin: 18px 0 0; font-size: 15px; }
</style>
