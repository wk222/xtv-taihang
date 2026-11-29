<script setup lang="ts">
/**
 * 【太行二开】评审抽屉：把一场评审会从头到尾摊开给人看 —— 每一轮机检说了什么、每位评审为什么过 / 不过、
 * 修改员改成了什么、最后的定稿是哪一版，以及（没开成时）具体是什么原因。
 *
 * 全站只有这一个（由 `GatePendingBadge` 挂载）：节点上的角标、失败提示、审批卡上的「查看评审过程」都是 `council.open(...)`。
 * 会还在开的时候实时更新（轮询）；落定之后自动停。
 */
import { ElDrawer, ElSkeleton } from "element-plus";
import { LoaderCircle } from "@lucide/vue";
import {
  councilDurationText, councilFinalTitle, councilLintModeText, councilLintText, councilNoteText, councilOpinionText,
  councilRoundResult, councilRoundResultText, councilSettled, councilSpeakerText, councilStatusText, councilTone
} from "~/utils/council";
import type { CouncilEntry } from "~/stores/council";

const council = useCouncilStore();
const target = computed(() => council.openTarget);
const entry = computed<CouncilEntry>(() => (target.value ? council.entryOf(target.value) : { run: null, state: "idle", error: "" }));
const run = computed(() => entry.value.run);
const tone = computed(() => (run.value ? councilTone(run.value) : "running"));

// 会还在开就盯着；落定（开完 / 取消 / 失败过了观察期 / 没有这场会）自动退订。
let stop: (() => void) | undefined;
watch(target, (value) => {
  stop?.();
  stop = value ? council.watchRun(value, entry => councilSettled(entry)) : undefined;
}, { immediate: true });

// 用时要走字（进行中才需要），每秒一次足够。
const now = ref(Date.now());
const ticker = setInterval(() => { now.value = Date.now(); }, 1000);

onBeforeUnmount(() => {
  stop?.();
  clearInterval(ticker);
});

const title = computed(() => (run.value ? `评审会 · 任务 ${run.value.generationId}` : "评审会"));
const duration = computed(() => (run.value ? councilDurationText(run.value, now.value) : ""));
const loading = computed(() => !run.value && (entry.value.state === "loading" || entry.value.state === "idle"));
</script>

<template>
  <ElDrawer
    :model-value="Boolean(target)"
    :title="title"
    direction="rtl"
    size="min(560px, 100vw)"
    append-to-body
    @update:model-value="(open: boolean) => { if (!open) council.close(); }"
  >
    <div class="council" data-testid="council-drawer">
      <ElSkeleton v-if="loading" :rows="6" animated />
      <p v-else-if="!run && entry.state === 'missing'" class="council-empty" data-testid="council-missing">
        这个任务没有评审记录：它不是评审会任务，或者评审会还没有开始。
      </p>
      <p v-else-if="!run" class="council-error" role="alert" data-testid="council-load-error">{{ entry.error }}</p>

      <template v-else>
        <header class="council-head">
          <span class="council-status" :class="`is-${tone}`" data-testid="council-status">
            <LoaderCircle v-if="tone === 'running'" :size="15" class="spin" aria-hidden="true" />
            {{ councilStatusText(run) }}
          </span>
          <small v-if="duration" data-testid="council-duration">用时 {{ duration }}</small>
        </header>

        <!-- 最近一次刷新没成功：手里还是上一次读到的内容，要说清楚，别让人把旧内容当成最新的 -->
        <p v-if="entry.error" class="council-stale" role="status" data-testid="council-stale">
          最近一次刷新失败（{{ entry.error }}），下面是上一次读到的内容。
        </p>

        <section v-if="run.error" class="council-alert is-error" role="alert" data-testid="council-error">
          <strong>{{ run.note === "not_started" ? "评审会没有开成" : "评审会没有开完" }}</strong>
          <p>{{ run.error }}</p>
        </section>
        <section v-else-if="tone === 'block'" class="council-alert is-warn" data-testid="council-blocked">
          <strong>没有通过评审</strong>
          <p>{{ councilNoteText(run.note) || "仍有必改项没改掉" }}。下面的定稿只是最后一版修改稿；用它去生成视频，批准时要明确放行「评审会」。</p>
        </section>

        <dl class="council-facts">
          <div>
            <dt>发言人</dt>
            <dd data-testid="council-speaker">{{ councilSpeakerText(run.config.model) }}</dd>
          </div>
          <div>
            <dt>轮数上限</dt>
            <dd>{{ run.config.rounds }} 轮</dd>
          </div>
          <div>
            <dt>评审角色</dt>
            <dd>{{ run.config.critics.join("、") || "—" }}</dd>
          </div>
          <div>
            <dt>机检</dt>
            <dd>{{ councilLintModeText(run.config.lintMode) }}</dd>
          </div>
        </dl>

        <section v-if="run.rounds.length > 0">
          <h4>评审过程</h4>
          <ol class="council-rounds">
            <li v-for="round in run.rounds" :key="round.index" data-testid="council-round">
              <header>
                <b>第 {{ round.index }} 轮</b>
                <span class="council-chip" :class="`is-${councilRoundResult(round)}`">{{ councilRoundResultText(councilRoundResult(round)) }}</span>
                <small>{{ councilLintText(round.lint) }}</small>
              </header>

              <ul v-if="round.lint.errors.length > 0 || round.lint.warnings.length > 0" class="council-lint">
                <li v-for="issue in round.lint.errors" :key="`e-${issue.code}`" class="is-error">{{ issue.message }}</li>
                <li v-for="issue in round.lint.warnings" :key="`w-${issue.code}`" class="is-warn">{{ issue.message }}</li>
              </ul>

              <ul class="council-opinions">
                <li v-for="opinion in round.opinions" :key="opinion.role" data-testid="council-opinion">
                  <div class="council-opinion-head">
                    <b>{{ opinion.role }}</b>
                    <span class="council-chip" :class="opinion.passed ? 'is-pass' : 'is-revise'">{{ councilOpinionText(opinion) }}</span>
                  </div>
                  <ul v-if="opinion.issues.length > 0" class="council-issues">
                    <li v-for="(issue, index) in opinion.issues" :key="index">{{ issue }}</li>
                  </ul>
                  <ul v-if="opinion.suggestions.length > 0" class="council-suggestions">
                    <li v-for="(suggestion, index) in opinion.suggestions" :key="index">建议：{{ suggestion }}</li>
                  </ul>
                  <p v-if="opinion.note" class="council-note">{{ opinion.note }}</p>
                  <details v-if="opinion.raw" class="council-raw">
                    <summary>模型原话</summary>
                    <pre>{{ opinion.raw }}</pre>
                  </details>
                </li>
              </ul>

              <details v-if="round.revision" class="council-revision" data-testid="council-revision">
                <summary>
                  修改员改出的新稿
                  <em v-if="round.revision.unreviewed">（最后一版，之后没有再评审）</em>
                </summary>
                <pre>{{ round.revision.text }}</pre>
              </details>
            </li>
          </ol>
        </section>

        <section v-if="run.finalText">
          <h4>{{ councilFinalTitle(run) }}</h4>
          <pre class="council-final" data-testid="council-final">{{ run.finalText }}</pre>
        </section>
      </template>
    </div>
  </ElDrawer>
</template>

<style scoped>
.council {
  display: flex;
  flex-direction: column;
  gap: 14px;
  font-size: 13px;
}
.council h4 {
  margin: 0 0 8px;
  font-size: 13px;
  color: var(--el-text-color-regular);
}
.council-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.council-head small,
.council-rounds header small {
  color: var(--el-text-color-secondary);
}
.council-status {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 15px;
  font-weight: 600;
}
.council-status.is-running { color: var(--el-color-primary); }
.council-status.is-pass { color: var(--el-color-success); }
.council-status.is-block { color: var(--el-color-warning); }
.council-status.is-fail,
.council-status.is-cancel { color: var(--el-color-danger); }

.council-alert {
  padding: 10px 12px;
  border-radius: 6px;
}
.council-alert p {
  margin: 4px 0 0;
  line-height: 1.6;
  word-break: break-word;
}
.council-alert.is-error {
  color: var(--el-color-danger);
  background: var(--el-color-danger-light-9);
  border: 1px solid var(--el-color-danger-light-5);
}
.council-alert.is-warn {
  color: var(--el-color-warning-dark-2, var(--el-color-warning));
  background: var(--el-color-warning-light-9);
  border: 1px solid var(--el-color-warning-light-5);
}
.council-stale,
.council-empty {
  margin: 0;
  color: var(--el-text-color-secondary);
}
.council-error {
  margin: 0;
  color: var(--el-color-danger);
}

.council-facts {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 28px;
  margin: 0;
}
.council-facts dt {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.council-facts dd {
  margin: 2px 0 0;
  font-weight: 600;
}

.council-rounds,
.council-opinions {
  margin: 0;
  padding: 0;
  list-style: none;
}
.council-rounds > li {
  margin-bottom: 12px;
  padding: 10px 12px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
  background: var(--el-fill-color-extra-light, transparent);
}
.council-rounds header {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}
.council-chip {
  padding: 1px 8px;
  border-radius: 10px;
  font-size: 12px;
  color: var(--el-text-color-regular);
  background: var(--el-fill-color);
}
.council-chip.is-pass { color: var(--el-color-success); background: var(--el-color-success-light-9); }
.council-chip.is-revise { color: var(--el-color-warning-dark-2, var(--el-color-warning)); background: var(--el-color-warning-light-9); }
.council-chip.is-running { color: var(--el-color-primary); background: var(--el-color-primary-light-9); }

.council-lint {
  margin: 0 0 8px;
  padding-left: 18px;
}
.council-lint .is-error { color: var(--el-color-danger); }
.council-lint .is-warn { color: var(--el-color-warning); }

.council-opinions > li {
  padding: 8px 0;
  border-top: 1px dashed var(--el-border-color-lighter);
}
.council-opinion-head {
  display: flex;
  align-items: center;
  gap: 8px;
}
.council-issues,
.council-suggestions {
  margin: 6px 0 0;
  padding-left: 18px;
  line-height: 1.6;
}
.council-suggestions { color: var(--el-text-color-secondary); }
.council-note {
  margin: 6px 0 0;
  color: var(--el-text-color-secondary);
}

.council details {
  margin-top: 6px;
}
.council summary {
  cursor: pointer;
  color: var(--el-text-color-secondary);
}
.council summary em {
  font-style: normal;
  color: var(--el-color-warning);
}
.council pre {
  max-height: 260px;
  margin: 6px 0 0;
  padding: 8px 10px;
  overflow: auto;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 6px;
  background: var(--el-fill-color-light);
  white-space: pre-wrap;
  word-break: break-word;
  font: inherit;
  line-height: 1.6;
}
.council .council-final {
  max-height: none;
}
</style>
