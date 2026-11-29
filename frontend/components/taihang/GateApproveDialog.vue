<script setup lang="ts">
/**
 * 【太行二开】审批对话框：让人在花钱之前看清「到底要提交什么」，再决定批准还是取消。
 *
 * 展示的一律是服务端算出的**真正要发给上游的内容**（`effectivePrompt` 是上游文本 + 自身提示词 + 素材词拼好之后的全文），
 * 而不是节点上写的那一段 —— 批准的是前者。批准请求带上看到的那份的 `contentHash`，内容在这期间变了服务端会拒。
 */
import { ElButton, ElCheckbox, ElDialog, ElInput, ElMessage, ElSkeleton } from "element-plus";
import { AudioLines, Film, Image as ImageIcon, TriangleAlert } from "@lucide/vue";
import { ErrorCode } from "@tabtv/api-client";
import { errorCode } from "~/utils/asyncState";
import { mediaThumbUrl } from "~/utils/authorizedMedia";
import { councilCoverageLegend, councilCoverageSegments, councilPromptCoverage, councilVerdictText } from "~/utils/council";
import {
  gateBlockedReason, gateDecisionText, gateErrorText, gateFormatBudget, gateFormatFen, gateFormatSpend,
  gateOverrideLabel, gateRecordTitle, gateRemainingText, gateSpecFormula, gateSpecText
} from "~/utils/gate";
import type { GateInput, GateOverride } from "~/utils/gate";

const gate = useGateStore();
const council = useCouncilStore();
const id = computed(() => gate.dialogId);
const record = computed(() => (id.value ? gate.records[id.value] : undefined));

const loading = ref(true);
const loadError = ref("");
const picked = ref<GateOverride[]>([]);
const note = ref("");
const submitting = ref(false);

async function reload() {
  if (!id.value) return;
  loading.value = true;
  loadError.value = "";
  try {
    await gate.loadRecord(id.value);
  } catch (cause) {
    loadError.value = gateErrorText(cause, "加载失败");
  } finally {
    loading.value = false;
  }
}

// 对话框换了任务（列表里点另一行）：勾选与备注是上一个任务的，不能带过来。
watch(id, () => {
  picked.value = [];
  note.value = "";
  void reload();
}, { immediate: true });

// ---- 参考输入的缩略图（受保护媒体，要带鉴权头取成 blob） ----------------------------------
const media = useAuthenticatedMedia();
const thumbKey = (item: GateInput) => `${item.order}:${item.mediaId}`;
watch(record, (value) => {
  media.release();
  const items = (value?.inputs ?? []).filter(item => item.mediaId && item.mediaKind === "image");
  void media.appendAll(items.map(item => ({ key: thumbKey(item), url: mediaThumbUrl(item.mediaId, 320) })));
}, { immediate: true });

const ROLE_LABEL: Record<string, string> = { first_frame: "首帧", last_frame: "尾帧", reference: "参考" };
const KIND_LABEL: Record<string, string> = { text: "文本", generation: "上游生成", material: "素材", voice: "音色", reference: "参考" };
function inputLabel(item: GateInput) {
  const role = item.role ? ROLE_LABEL[item.role] ?? item.role : "";
  const kind = KIND_LABEL[item.kind] ?? item.kind;
  return role ? `${role} · ${kind}` : kind;
}

// ---- 状态 -------------------------------------------------------------------------------
const lintErrors = computed(() => record.value?.lint?.errors ?? []);
const lintWarnings = computed(() => record.value?.lint?.warnings ?? []);
const required = computed(() => record.value?.requiredOverrides ?? []);
const blocked = computed(() => (loading.value ? "正在加载" : gateBlockedReason(record.value, picked.value)));
const decided = computed(() => Boolean(record.value?.decision));
// 评审会一行：策略要求评审、或这段提示词确实评审过，都要说；没有评审过也不要求的，不打扰。
const councilText = computed(() => {
  const item = record.value;
  if (!item || (!item.requireCouncil && !item.councilVerdict)) return "";
  if (!item.councilVerdict) return "按策略需要过评审会，还没有评审结论";
  return `评审会：${councilVerdictText(item.councilVerdict) || item.councilVerdict}`;
});
// 审批卡上只有评审记录号：读出那场会的定稿，才知道提示词里哪一段是评审过的（闸门认「评审过」就是看定稿整段出现在提示词里）。
// 定稿之外的内容（评审之后追加的）高亮出来 —— 批准的人要知道这一部分没有人审过。
const councilRunId = computed(() => record.value?.councilRunId ?? "");
watch(councilRunId, (runId) => {
  if (runId) void council.ensure({ runId });
}, { immediate: true });
const coverage = computed(() => councilPromptCoverage(
  record.value?.effectivePrompt, councilRunId.value ? council.entryOf({ runId: councilRunId.value }).run?.finalText : undefined
));
const promptParts = computed(() => councilCoverageSegments(coverage.value));
const coverageLegend = computed(() => councilCoverageLegend(coverage.value));
const summary = computed(() => gate.summary);
// 规格与算式都来自服务端受理时存下的那一份，不在前端按当前设置重算（旧记录没有规格，两者都是空串，整行不显示）。
const specText = computed(() => gateSpecText(record.value?.spec, record.value?.resultType));
const specFormula = computed(() => gateSpecFormula(record.value?.spec, record.value?.estFen));

function toggleOverride(item: GateOverride, on: boolean) {
  picked.value = on ? [...new Set([...picked.value, item])] : picked.value.filter(value => value !== item);
}

async function approve() {
  const item = record.value;
  if (!item || blocked.value || submitting.value) return;
  submitting.value = true;
  try {
    await gate.approve(item.generationId, {
      contentHash: item.contentHash,
      ...(picked.value.length > 0 ? { overrides: [...picked.value] } : {}),
      ...(note.value.trim() ? { note: note.value.trim() } : {})
    });
    ElMessage.success("已批准，开始提交");
    gate.close();
  } catch (cause) {
    ElMessage.error(gateErrorText(cause));
    // 内容变了 / 已被别处处理：重新读一遍，让界面如实反映，而不是让用户对着旧内容再点一次。
    const code = errorCode(cause);
    if (code === ErrorCode.VERSION_CONFLICT || code === ErrorCode.INVALID_STATE_TRANSITION) await reload();
  } finally {
    submitting.value = false;
  }
}

async function reject() {
  const item = record.value;
  if (!item || submitting.value || decided.value) return;
  submitting.value = true;
  try {
    await gate.reject(item.generationId, note.value.trim() || undefined);
    ElMessage.success("已取消，这次不会提交给上游");
    gate.close();
  } catch (cause) {
    ElMessage.error(gateErrorText(cause, "取消失败"));
    const code = errorCode(cause);
    if (code === ErrorCode.INVALID_STATE_TRANSITION) await reload();
  } finally {
    submitting.value = false;
  }
}
</script>

<template>
  <ElDialog
    :model-value="Boolean(id)"
    :title="record ? `审批 · ${gateRecordTitle(record)}` : '审批'"
    width="min(720px, 96vw)"
    :close-on-click-modal="false"
    append-to-body
    @update:model-value="(open: boolean) => { if (!open) gate.close(); }"
  >
    <ElSkeleton v-if="loading && !record" :rows="6" animated />
    <p v-else-if="loadError && !record" class="gate-error" role="alert">{{ loadError }}</p>
    <div v-else-if="record" class="gate-dialog" data-testid="gate-dialog">
      <p v-if="decided" class="gate-banner" data-testid="gate-decided">这个任务{{ gateDecisionText(record.decision) }}，不能再批准。</p>

      <dl class="gate-facts">
        <div v-if="specText">
          <dt>规格</dt>
          <dd data-testid="gate-spec">{{ specText }}</dd>
        </div>
        <div>
          <dt>预计花费</dt>
          <dd data-testid="gate-est">{{ gateFormatFen(record.estFen) }}</dd>
        </div>
        <div>
          <dt>自动取消</dt>
          <dd>{{ gateRemainingText(record.expiresAt) || "—" }}</dd>
        </div>
        <div v-if="summary">
          <dt>今日预算</dt>
          <dd data-testid="gate-budget">已批准 {{ gateFormatSpend(summary.todayApprovedFen) }} / {{ gateFormatBudget(summary.dailyBudgetFen) }}</dd>
        </div>
      </dl>
      <p v-if="specFormula" class="gate-hint" data-testid="gate-formula">计价：{{ specFormula }}</p>
      <p v-if="record.estFen <= 0" class="gate-hint">这个模型还没设单价（或是免费通道）：系统估不出这次的花费，也不会计入今日预算。</p>

      <p v-if="record.prevSuccessId" class="gate-warn" data-testid="gate-prev-success">
        <TriangleAlert :size="14" aria-hidden="true" />
        相同的内容之前已经成功生成过一次（任务 {{ record.prevSuccessId }}），再提交一次会重复花钱。
      </p>

      <section>
        <h4>真正会发给上游的提示词</h4>
        <!-- ⚠️ <pre> 里的空白原样显示：下面必须写成一行，不能为了好看换行缩进，否则会往提示词里插空白 -->
        <pre class="gate-prompt" data-testid="gate-prompt"><template v-if="promptParts.length > 0"><template v-for="(part, index) in promptParts" :key="index"><mark v-if="!part.reviewed" class="gate-unreviewed" title="评审会没有评过这一段" data-testid="gate-unreviewed">{{ part.text }}</mark><template v-else>{{ part.text }}</template></template></template><template v-else>{{ record.effectivePrompt || "（空）" }}</template></pre>
        <p v-if="coverageLegend" class="gate-coverage" :class="{ 'is-partial': coverage.kind === 'partial' }" data-testid="gate-coverage">{{ coverageLegend }}</p>
      </section>

      <section v-if="record.inputs.length > 0">
        <h4>参考输入</h4>
        <ul class="gate-inputs">
          <li v-for="item in record.inputs" :key="`${item.order}`">
            <div class="gate-thumb">
              <img v-if="media.urls.value[thumbKey(item)]" :src="media.urls.value[thumbKey(item)]" :alt="inputLabel(item)">
              <Film v-else-if="item.mediaKind === 'video'" :size="22" aria-hidden="true" />
              <AudioLines v-else-if="item.mediaKind === 'audio' || item.kind === 'voice'" :size="22" aria-hidden="true" />
              <ImageIcon v-else :size="22" aria-hidden="true" />
            </div>
            <small>{{ inputLabel(item) }}</small>
            <p v-if="item.textPreview">{{ item.textPreview }}</p>
          </li>
        </ul>
      </section>

      <section v-if="lintErrors.length > 0 || lintWarnings.length > 0">
        <h4>机检</h4>
        <ul class="gate-lint">
          <li v-for="issue in lintErrors" :key="`e-${issue.code}-${issue.message}`" class="error">{{ issue.message }}</li>
          <li v-for="issue in lintWarnings" :key="`w-${issue.code}-${issue.message}`" class="warn">{{ issue.message }}</li>
        </ul>
      </section>

      <p v-if="councilText" class="gate-hint" data-testid="gate-council">
        {{ councilText }}
        <button v-if="record.councilRunId" type="button" class="gate-link" data-testid="gate-council-open" @click="council.open({ runId: record.councilRunId })">查看评审过程</button>
      </p>

      <section v-if="required.length > 0 && !decided" class="gate-overrides">
        <ElCheckbox
          v-for="item in required"
          :key="item"
          :model-value="picked.includes(item)"
          :data-testid="`gate-override-${item}`"
          @update:model-value="(on: unknown) => toggleOverride(item, Boolean(on))"
        >{{ gateOverrideLabel(item) }}</ElCheckbox>
      </section>

      <ElInput v-if="!decided" v-model="note" type="textarea" :rows="2" maxlength="200" placeholder="备注（可选）" />
    </div>

    <template #footer>
      <span class="gate-footer-hint" data-testid="gate-blocked">{{ !decided ? blocked : "" }}</span>
      <ElButton :disabled="!record || decided || submitting" data-testid="gate-reject" @click="reject">取消这次生成</ElButton>
      <ElButton
        type="warning"
        :disabled="Boolean(blocked) || submitting"
        :loading="submitting"
        data-testid="gate-approve"
        @click="approve"
      >批准并提交</ElButton>
    </template>
  </ElDialog>
</template>

<style scoped>
.gate-dialog {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.gate-facts {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 28px;
  margin: 0;
}
.gate-facts dt {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.gate-facts dd {
  margin: 2px 0 0;
  font-size: 15px;
  font-weight: 600;
}
.gate-dialog h4 {
  margin: 0 0 6px;
  font-size: 13px;
  color: var(--el-text-color-regular);
}
.gate-prompt {
  max-height: 240px;
  margin: 0;
  padding: 10px 12px;
  overflow: auto;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 6px;
  background: var(--el-fill-color-light);
  white-space: pre-wrap;
  word-break: break-word;
  font: inherit;
  line-height: 1.6;
}
.gate-inputs {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.gate-inputs li {
  width: 96px;
}
.gate-thumb {
  display: grid;
  place-items: center;
  width: 96px;
  height: 72px;
  overflow: hidden;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 6px;
  color: var(--el-text-color-secondary);
  background: var(--el-fill-color-light);
}
.gate-thumb img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.gate-inputs small {
  display: block;
  margin-top: 3px;
  color: var(--el-text-color-secondary);
}
.gate-inputs p {
  margin: 2px 0 0;
  font-size: 12px;
  line-height: 1.4;
  word-break: break-word;
}
.gate-lint {
  margin: 0;
  padding-left: 18px;
}
.gate-lint .error {
  color: var(--el-color-danger);
}
.gate-lint .warn {
  color: var(--el-color-warning);
}
.gate-overrides {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  padding: 8px 12px;
  border: 1px solid var(--el-color-danger-light-5);
  border-radius: 6px;
  background: var(--el-color-danger-light-9);
}
.gate-warn,
.gate-banner {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0;
  padding: 8px 12px;
  border-radius: 6px;
  color: var(--el-color-warning-dark-2, var(--el-color-warning));
  background: var(--el-color-warning-light-9);
}
.gate-hint {
  margin: 0;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.gate-link {
  margin-left: 8px;
  padding: 0;
  border: 0;
  color: var(--el-color-primary);
  background: none;
  font-size: 12px;
  cursor: pointer;
}
.gate-link:hover {
  text-decoration: underline;
}
/* 评审之后追加的内容：黄底。颜色之外还有 title 与下面的文字说明，不靠颜色一种线索 */
.gate-unreviewed {
  border-radius: 3px;
  color: inherit;
  background: var(--el-color-warning-light-7);
}
.gate-coverage {
  margin: 6px 0 0;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.gate-coverage.is-partial {
  color: var(--el-color-warning-dark-2, var(--el-color-warning));
}
.gate-error {
  color: var(--el-color-danger);
}
.gate-footer-hint {
  margin-right: 12px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
</style>
