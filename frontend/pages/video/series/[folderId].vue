<script setup lang="ts">
/**
 * 【太行二开】系列（连续剧）主页：系列 = 文件夹，一集 = 文件夹里的一个项目（一块画布）。
 *
 * 三个页签：总览（梗概 / 全剧圣经 / 精简记忆）、角色（角色卡：固定外观逐字复用）、分集（每集一张卡，点进去就是那一集的画布）。
 * 同一系列里任何一集的智能体会话，系统提示词里都会自动带上这里的设定（series_update 写、这里也能手改）。
 *
 * ⚠️ 「精简记忆」每一轮都进智能体提示词，限 1500 字；圣经可长（提示词里只带前 3000 字）。
 * ⚠️ 角色整表保存：提交被拒（重名、超长）时服务端保留原样，页面上的草稿不丢。
 */
import type { components as ApiComponents } from "@xtv/api-client";
import { ChevronLeft, Plus, Sparkles, Trash2, Video } from "@lucide/vue";
import { ElMessage } from "element-plus";
import { projectCoverUrl } from "~/utils/authorizedMedia";
import { projectCanvasPath } from "~/utils/projectKind";

definePageMeta({ layout: "platform" });

type Series = ApiComponents["schemas"]["Series"];
type Character = ApiComponents["schemas"]["SeriesCharacter"];
type ProjectResponse = ApiComponents["schemas"]["Project"];

const MEMORY_MAX = 1500;
const LOGLINE_MAX = 500;
const APPEARANCE_MAX = 500;

const go = navigateTo;
const route = useRoute();
const folderId = computed(() => String(route.params.folderId ?? ""));
const api = useApi();
const { select } = useCurrentSeries();

const series = ref<Series | null>(null);
const loadError = ref("");
const tab = ref<"overview" | "characters" | "episodes">("overview");
const saving = ref(false);
const creating = ref(false);

const draft = reactive({ logline: "", bible: "", memory: "" });
const chars = ref<Character[]>([]);

const { urls: coverUrls, appendAll: loadCovers } = useAuthenticatedMedia();

const overviewDirty = computed(() => !!series.value
  && (draft.logline !== series.value.logline || draft.bible !== series.value.bible || draft.memory !== series.value.memory));
const charsDirty = computed(() => !!series.value
  && JSON.stringify(chars.value.map(normChar)) !== JSON.stringify((series.value.characters ?? []).map(normChar)));

function normChar(c: Character) {
  return { name: (c.name ?? "").trim(), appearance: c.appearance ?? "", voice: c.voice ?? "", note: c.note ?? "", refs: c.refMediaIds ?? [] };
}

function adopt(next: Series, keep: { overview?: boolean; chars?: boolean } = {}) {
  series.value = next;
  if (!keep.overview) Object.assign(draft, { logline: next.logline, bible: next.bible, memory: next.memory });
  if (!keep.chars) chars.value = (next.characters ?? []).map(c => ({ ...c, refMediaIds: [...(c.refMediaIds ?? [])] }));
  void loadCovers((next.episodes ?? []).map(e => ({ key: e.id, url: projectCoverUrl(e) })));
}

async function load() {
  loadError.value = "";
  try {
    adopt(await api<Series>(`/series/${folderId.value}`));
  } catch (cause) {
    loadError.value = (cause as { message?: string })?.message || "系列加载失败";
  }
}

function errText(cause: unknown, fallback: string) {
  return (cause as { message?: string })?.message || fallback;
}

async function saveOverview() {
  if (saving.value || !series.value) return;
  saving.value = true;
  try {
    adopt(await api<Series>(`/series/${folderId.value}`, { method: "PUT", body: { ...draft } }), { chars: true });
    ElMessage.success("已保存");
  } catch (cause) {
    ElMessage.error(errText(cause, "保存失败"));
  } finally {
    saving.value = false;
  }
}

async function saveChars() {
  if (saving.value || !series.value) return;
  saving.value = true;
  try {
    const body = { characters: chars.value.map(c => ({ ...c, name: (c.name ?? "").trim() })) };
    adopt(await api<Series>(`/series/${folderId.value}/characters`, { method: "PUT", body }), { overview: true });
    ElMessage.success("角色已保存");
  } catch (cause) {
    ElMessage.error(errText(cause, "保存失败"));
  } finally {
    saving.value = false;
  }
}

async function enableSeries() {
  try {
    adopt(await api<Series>(`/series/${folderId.value}`, { method: "PUT", body: { isSeries: true } }));
  } catch (cause) {
    ElMessage.error(errText(cause, "设置失败"));
  }
}

function addChar() {
  chars.value.push({ name: "", appearance: "", voice: "", note: "", refMediaIds: [] });
}

function removeChar(index: number) {
  chars.value.splice(index, 1);
}

const nextEpisodeNo = computed(() =>
  Math.max(0, ...(series.value?.episodes ?? []).map(e => e.episodeNo ?? 0)) + 1);

/** 新建一集：建项目 → 放进这个文件夹 → 设集号 → 进画布。三步里任何一步失败都停下并报错（已建的项目留在文件夹里，不会丢）。 */
async function createEpisode() {
  if (creating.value) return;
  creating.value = true;
  const no = nextEpisodeNo.value;
  try {
    const project = await api<ProjectResponse>("/projects", { method: "POST", body: { name: `第${no}集` } });
    if (!project.id) return;
    await api(`/projects/${project.id}`, { method: "PATCH", body: { folderId: folderId.value } });
    await api(`/projects/${project.id}/episode`, { method: "PUT", body: { episodeNo: no } });
    await go(projectCanvasPath({ id: project.id }));
  } catch (cause) {
    ElMessage.error(errText(cause, "新建失败"));
    void load();
  } finally {
    creating.value = false;
  }
}

/** 把这个系列设为创造页的当前系列，去那里用对话创作新的一集（项目自动放进系列并编集号）。 */
function createWithAgent() {
  if (!series.value) return;
  select({ id: series.value.folderId, name: series.value.name });
  void go("/create");
}

async function setEpisodeNo(id: string, raw: string) {
  const text = raw.trim();
  const no = text === "" ? null : Number(text);
  if (no !== null && (!Number.isInteger(no) || no < 1 || no > 9999)) {
    ElMessage.error("集号要填 1~9999 的整数");
    return;
  }
  try {
    await api(`/projects/${id}/episode`, { method: "PUT", body: { episodeNo: no } });
    adopt(await api<Series>(`/series/${folderId.value}`), { overview: !!overviewDirty.value, chars: !!charsDirty.value });
  } catch (cause) {
    ElMessage.error(errText(cause, "设置失败"));
  }
}

onMounted(load);
</script>

<template>
  <main class="portal-page series-page">
    <header class="library-head">
      <div class="library-crumb">
        <NuxtLink to="/video/series" class="crumb-back"><ChevronLeft :size="15" />系列</NuxtLink>
        <span class="crumb-divider" />
        <h1><strong>{{ series?.name ?? "…" }}</strong></h1>
      </div>
      <div class="library-tools">
        <button v-if="series?.isSeries" type="button" class="library-command" title="去创造页，用对话创作新的一集" @click="createWithAgent">
          <Sparkles :size="15" />对话创作第 {{ nextEpisodeNo }} 集
        </button>
        <button v-if="series?.isSeries" type="button" class="library-command" :disabled="creating" @click="createEpisode">
          <Plus :size="15" />空白画布
        </button>
      </div>
    </header>

    <div v-if="loadError" class="portal-empty wide">
      {{ loadError }} <button type="button" class="portal-link-button" @click="load">重试</button>
    </div>

    <template v-else-if="series">
      <div v-if="!series.isSeries" class="series-banner">
        这个文件夹还没有设为系列。设为系列后，它里面每一集的智能体都会自动读到这里的设定（梗概、角色卡、画面规则）。
        <button type="button" class="library-command" @click="enableSeries">设为系列</button>
      </div>

      <div class="work-filter series-tabs" role="tablist">
        <button type="button" role="tab" :aria-selected="tab === 'overview'" :class="{ active: tab === 'overview' }" @click="tab = 'overview'">
          总览{{ overviewDirty ? " ●" : "" }}
        </button>
        <button type="button" role="tab" :aria-selected="tab === 'characters'" :class="{ active: tab === 'characters' }" @click="tab = 'characters'">
          角色（{{ chars.length }}）{{ charsDirty ? " ●" : "" }}
        </button>
        <button type="button" role="tab" :aria-selected="tab === 'episodes'" :class="{ active: tab === 'episodes' }" @click="tab = 'episodes'">
          分集（{{ series.episodes.length }}）
        </button>
      </div>

      <!-- 总览 -->
      <section v-show="tab === 'overview'" class="series-form">
        <label class="series-field">
          <span>一句话梗概 <em>{{ draft.logline.length }}/{{ LOGLINE_MAX }}</em></span>
          <textarea v-model="draft.logline" rows="2" :maxlength="LOGLINE_MAX" placeholder="例：老卫生室门口，四条太行犬的一天" />
        </label>
        <label class="series-field">
          <span>
            精简记忆 <em :class="{ over: draft.memory.length > MEMORY_MAX }">{{ draft.memory.length }}/{{ MEMORY_MAX }}</em>
            <small>画面规则 + 当前进度。每一轮都会带进智能体，别写长</small>
          </span>
          <textarea v-model="draft.memory" rows="6" placeholder="例：全片无人，写实风格，画面无字幕。当前进度：第 1 集已提交，等批准。" />
        </label>
        <label class="series-field">
          <span>全剧圣经 <small>集数表、场景表、画面与声音规则；智能体最多读前 3000 字</small></span>
          <textarea v-model="draft.bible" rows="16" placeholder="Markdown 即可。" />
        </label>
        <div class="series-actions">
          <button type="button" class="library-command primary" :disabled="!overviewDirty || saving || draft.memory.length > MEMORY_MAX" @click="saveOverview">
            {{ saving ? "保存中" : "保存" }}
          </button>
          <span v-if="overviewDirty" class="series-hint">有未保存的修改</span>
        </div>
      </section>

      <!-- 角色 -->
      <section v-show="tab === 'characters'" class="series-form">
        <p class="series-hint">
          「固定外观」是跨集长相一致的抓手：智能体会把它逐字写进每一集每一镜的提示词。写物种 / 品种、毛色或服装、体型、最显眼的 1~2 个特征。
        </p>
        <div class="series-chars">
          <article v-for="(c, index) in chars" :key="index" class="series-char">
            <div class="series-char-head">
              <input v-model="c.name" maxlength="64" placeholder="角色名" aria-label="角色名">
              <button type="button" class="series-icon" title="删除角色" @click="removeChar(index)"><Trash2 :size="15" /></button>
            </div>
            <label class="series-field">
              <span>固定外观 <em>{{ (c.appearance ?? "").length }}/{{ APPEARANCE_MAX }}</em></span>
              <textarea v-model="c.appearance" rows="3" :maxlength="APPEARANCE_MAX" placeholder="例：黑色短毛太行犬，体型中等偏瘦，耳尖直立，尾巴下垂" />
            </label>
            <div class="series-row">
              <label class="series-field"><span>音色</span><input v-model="c.voice" maxlength="200" placeholder="例：低沉沙哑"></label>
              <label class="series-field"><span>备注</span><input v-model="c.note" maxlength="500" placeholder="性格、禁忌"></label>
            </div>
            <p v-if="c.refMediaIds?.length" class="series-hint">已关联 {{ c.refMediaIds.length }} 张参考图</p>
          </article>
          <button type="button" class="series-char add" @click="addChar"><Plus :size="22" />添加角色</button>
        </div>
        <div class="series-actions">
          <button type="button" class="library-command primary" :disabled="!charsDirty || saving" @click="saveChars">
            {{ saving ? "保存中" : "保存角色" }}
          </button>
          <span v-if="charsDirty" class="series-hint">有未保存的修改</span>
        </div>
      </section>

      <!-- 分集 -->
      <section v-show="tab === 'episodes'" class="library-grid">
        <article class="library-card">
          <button type="button" class="library-thumb create" :disabled="creating || !series.isSeries" @click="createEpisode">
            <Plus :size="26" /><span>新建第 {{ nextEpisodeNo }} 集</span>
          </button>
          <div class="library-meta"><div class="library-meta-text"><h3>每一集是一块独立画布</h3></div></div>
        </article>
        <article v-for="e in series.episodes" :key="e.id" class="library-card">
          <button type="button" class="library-thumb" @click="go(projectCanvasPath({ id: e.id }))">
            <img v-if="coverUrls[e.id]" :src="coverUrls[e.id]" :alt="e.name">
            <Video v-else :size="26" />
          </button>
          <div class="library-meta">
            <div class="library-meta-text">
              <h3>{{ e.name }}</h3>
              <p>{{ e.updatedAt ? new Date(e.updatedAt).toLocaleDateString("zh-CN") : "" }}</p>
            </div>
            <label class="series-epno" title="集号">
              第<input :value="e.episodeNo ?? ''" inputmode="numeric" maxlength="4" @change="setEpisodeNo(e.id, ($event.target as HTMLInputElement).value)">集
            </label>
          </div>
        </article>
        <div v-if="!series.episodes.length" class="portal-empty wide">还没有分集。点「新建第 1 集」，会建一个项目放进这个系列并进入画布。</div>
      </section>
    </template>
  </main>
</template>

<style scoped>
.series-banner { display: flex; align-items: center; justify-content: space-between; gap: 16px; margin-bottom: 16px; padding: 12px 16px; border: 1px dashed var(--portal-cyan-line); border-radius: 10px; color: var(--portal-text-soft); background: var(--portal-cyan-soft); font-size: 13px; }
.series-tabs { display: inline-flex; margin-bottom: 20px; }
.series-form { display: grid; gap: 16px; max-width: 880px; }
.series-field { display: grid; gap: 6px; min-width: 0; }
.series-field > span { display: flex; align-items: baseline; gap: 8px; color: var(--portal-text-soft); font-size: 13px; }
.series-field em { color: var(--portal-faint); font-size: 12px; font-style: normal; }
.series-field em.over { color: #e5484d; }
.series-field small, .series-hint { color: var(--portal-muted); font-size: 12px; }
.series-form textarea, .series-form input, .series-epno input { width: 100%; border: 1px solid var(--portal-line); border-radius: 8px; padding: 9px 12px; color: var(--portal-text); background: var(--portal-input-bg); font: inherit; font-size: 13px; line-height: 1.6; outline: 0; resize: vertical; }
.series-form textarea:focus, .series-form input:focus { border-color: var(--portal-cyan-line); }
.series-actions { display: flex; align-items: center; gap: 12px; }
.library-command.primary:not(:disabled) { border-color: var(--portal-cyan-line); color: var(--portal-cyan); background: var(--portal-cyan-soft); }
.series-chars { display: grid; grid-template-columns: repeat(auto-fill, minmax(340px, 1fr)); gap: 16px; }
.series-char { display: grid; gap: 10px; align-content: start; padding: 14px; border: 1px solid var(--portal-line); border-radius: 10px; background: var(--portal-surface); }
.series-char.add { place-items: center; align-content: center; min-height: 160px; border-style: dashed; color: var(--portal-muted); background: transparent; }
.series-char.add:hover { border-color: var(--portal-cyan-line); color: var(--portal-cyan); }
.series-char-head { display: flex; gap: 8px; }
.series-char-head input { font-weight: 600; }
.series-icon { flex: none; width: 36px; border: 1px solid var(--portal-line); border-radius: 8px; color: var(--portal-muted); background: transparent; display: grid; place-items: center; }
.series-icon:hover { color: #e5484d; border-color: #e5484d; }
.series-row { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; }
.series-epno { display: inline-flex; align-items: center; gap: 4px; color: var(--portal-muted); font-size: 12px; white-space: nowrap; }
.series-epno input { width: 44px; padding: 4px 6px; text-align: center; }
</style>
