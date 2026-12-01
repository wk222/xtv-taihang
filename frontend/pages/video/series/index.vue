<script setup lang="ts">
/**
 * 【太行二开】系列列表：连续剧的入口（侧栏「系列」）。
 *
 * 系列 = 文件夹（`isSeries`）；点卡片进系列主页（总览 / 角色 / 分集）；
 * 「在这里创作」把它设为创造页的当前系列，新作品会自动放进去并编集号。
 */
import type { components as ApiComponents } from "@xtv/api-client";
import { Clapperboard, Plus, Sparkles, Users } from "@lucide/vue";
import { ElMessage } from "element-plus";

definePageMeta({ layout: "platform" });

type Folder = ApiComponents["schemas"]["Folder"];
type Series = ApiComponents["schemas"]["Series"];

const api = useApi();
const go = navigateTo;
const items = ref<Series[]>([]);
const loading = ref(true);
const loadError = ref("");
const naming = ref(false);
const draftName = ref("");
const creating = ref(false);
const nameInput = ref<HTMLInputElement>();
const { select } = useCurrentSeries();

async function load() {
  loading.value = true;
  loadError.value = "";
  try {
    const folders = (await api<Folder[]>("/folders")).filter(f => f.isSeries);
    items.value = await Promise.all(folders.map(f => api<Series>(`/series/${f.id}`)));
  } catch (cause) {
    loadError.value = (cause as { message?: string })?.message || "系列加载失败";
  } finally {
    loading.value = false;
  }
}

async function startNaming() {
  naming.value = true;
  draftName.value = "";
  await nextTick();
  nameInput.value?.focus();
}

async function createSeries() {
  const name = draftName.value.trim();
  if (!name || creating.value) return;
  creating.value = true;
  try {
    const folder = await api<Folder>("/folders", { method: "POST", body: { name } });
    await api(`/series/${folder.id}`, { method: "PUT", body: { isSeries: true } });
    await go(`/video/series/${folder.id}`);
  } catch (cause) {
    ElMessage.error((cause as { message?: string })?.message || "新建失败（名字可能与已有文件夹重复）");
  } finally {
    creating.value = false;
  }
}

function createIn(series: Series) {
  select({ id: series.folderId, name: series.name });
  void go("/create");
}

function episodeText(series: Series) {
  const n = series.episodes.length;
  return n ? `${n} 集` : "还没有分集";
}

onMounted(load);
</script>

<template>
  <main class="portal-page">
    <header class="library-head">
      <div class="library-crumb">
        <h1>系列 <small class="series-sub">连续剧：角色、设定与分集，跨集复用</small></h1>
      </div>
      <div class="library-tools">
        <form v-if="naming" class="series-new" @submit.prevent="createSeries">
          <input ref="nameInput" v-model="draftName" maxlength="60" placeholder="系列名，例：太行犬四狗开口" aria-label="系列名" @keyup.esc="naming = false">
          <button type="submit" class="library-command" :disabled="!draftName.trim() || creating">{{ creating ? "创建中" : "创建" }}</button>
          <button type="button" class="library-command" @click="naming = false">取消</button>
        </form>
        <button v-else type="button" class="library-command" @click="startNaming"><Plus :size="15" />新建系列</button>
      </div>
    </header>

    <div v-if="loadError" class="portal-empty wide">
      {{ loadError }} <button type="button" class="portal-link-button" @click="load">重试</button>
    </div>
    <div v-else-if="!loading && !items.length" class="portal-empty wide series-empty">
      <Clapperboard :size="28" />
      <strong>还没有系列</strong>
      <span>一个系列 = 一部连续剧：把角色的固定外观、画面规则写在系列里，每一集（一块画布）的智能体都会照着做，长相和风格才能跨集一致。</span>
      <button type="button" class="library-command" @click="startNaming"><Plus :size="15" />新建第一个系列</button>
    </div>

    <section v-else class="library-grid">
      <article v-for="s in items" :key="s.folderId" class="library-card series-card">
        <NuxtLink :to="`/video/series/${s.folderId}`" class="library-thumb folder series-thumb">
          <Clapperboard :size="30" />
          <span class="series-thumb-logline">{{ s.logline || "还没有一句话梗概" }}</span>
        </NuxtLink>
        <div class="library-meta">
          <div class="library-meta-text">
            <h3>{{ s.name }}</h3>
            <p><Users :size="12" /> {{ s.characters.length }} 个角色 · {{ episodeText(s) }}</p>
          </div>
          <button type="button" class="library-command series-create" title="设为创造页的当前系列并去创作" @click="createIn(s)">
            <Sparkles :size="14" />创作
          </button>
        </div>
      </article>
    </section>
  </main>
</template>

<style scoped>
.series-sub { margin-left: 10px; color: var(--portal-muted); font-size: 12px; font-weight: 400; }
.series-new { display: flex; gap: 8px; }
.series-new input { width: 260px; height: 38px; padding: 0 12px; border: 1px solid var(--portal-cyan-line); border-radius: 8px; color: var(--portal-text); background: var(--portal-input-bg); font-size: 13px; outline: 0; }
.series-empty { display: grid; justify-items: center; gap: 12px; padding: 56px 24px; color: var(--portal-muted); }
.series-empty strong { color: var(--portal-text); font-size: 16px; }
.series-empty span { max-width: 520px; font-size: 13px; line-height: 1.7; }
.series-thumb { text-decoration: none; padding: 16px; }
.series-thumb-logline { display: -webkit-box; max-width: 100%; overflow: hidden; -webkit-line-clamp: 2; -webkit-box-orient: vertical; color: var(--portal-text-soft); font-size: 12px; line-height: 1.5; text-align: center; }
.library-meta-text p { display: flex; align-items: center; gap: 4px; }
.series-create { min-height: 30px; padding: 0 10px; font-size: 12px; }
</style>
