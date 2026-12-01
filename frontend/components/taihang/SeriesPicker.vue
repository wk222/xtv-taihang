<script setup lang="ts">
/**
 * 【太行二开】创造页的「系列」选择条：选了系列，新建的项目就放进这个系列、领下一集的集号，
 * 智能体第一轮就读得到系列设定（角色卡 / 记忆 / 圣经）。不选 = 和以前一样建一个独立项目。
 */
import type { components as ApiComponents } from "@xtv/api-client";
import { Check, ChevronDown, Clapperboard } from "@lucide/vue";

type Folder = ApiComponents["schemas"]["Folder"];

const { current, select } = useCurrentSeries();
const api = useApi();
const list = ref<Folder[]>([]);
const open = ref(false);
const root = ref<HTMLElement>();

async function load() {
  try {
    const all = await api<Folder[]>("/folders");
    list.value = all.filter(f => f.isSeries);
    // 选中的系列已经被删掉 / 取消了系列：清掉，免得新项目往一个不存在的系列里放而报错
    if (current.value && !list.value.some(f => f.id === current.value?.id)) select(null);
    else if (current.value) {
      const fresh = list.value.find(f => f.id === current.value?.id);
      if (fresh && fresh.name !== current.value.name) select({ id: current.value.id, name: fresh.name ?? "" });
    }
  } catch {
    list.value = [];
  }
}

function pick(folder: Folder | null) {
  select(folder?.id ? { id: folder.id, name: folder.name ?? "" } : null);
  open.value = false;
}

function onDocClick(event: MouseEvent) {
  if (open.value && root.value && !root.value.contains(event.target as Node)) open.value = false;
}

onMounted(() => {
  void load();
  document.addEventListener("click", onDocClick);
});
onBeforeUnmount(() => document.removeEventListener("click", onDocClick));
</script>

<template>
  <div ref="root" class="series-picker">
    <button type="button" class="series-picker-trigger" :class="{ on: !!current }" aria-haspopup="listbox" :aria-expanded="open" @click="open = !open">
      <Clapperboard :size="15" />
      <span v-if="current">系列：<strong>《{{ current.name }}》</strong>，新作品会放进去并自动编集号</span>
      <span v-else>未选系列 · 创作的是独立项目</span>
      <ChevronDown :size="14" />
    </button>
    <div v-if="open" class="series-picker-menu" role="listbox">
      <button type="button" role="option" :aria-selected="!current" @click="pick(null)">
        <Check v-if="!current" :size="14" /><i v-else />不属于任何系列
      </button>
      <button v-for="f in list" :key="f.id" type="button" role="option" :aria-selected="current?.id === f.id" @click="pick(f)">
        <Check v-if="current?.id === f.id" :size="14" /><i v-else />《{{ f.name }}》
      </button>
      <div v-if="!list.length" class="series-picker-empty">还没有系列</div>
      <NuxtLink to="/video/series" class="series-picker-manage" @click="open = false">管理系列 / 新建系列 →</NuxtLink>
    </div>
  </div>
</template>

<style scoped>
.series-picker { position: relative; width: min(880px, 100%); margin: 20px auto 0; display: flex; justify-content: center; }
.series-picker-trigger { display: inline-flex; align-items: center; gap: 8px; max-width: 100%; min-height: 34px; padding: 0 14px; border: 1px solid var(--portal-line); border-radius: 999px; color: var(--portal-muted); background: var(--portal-surface); font-size: 12px; cursor: pointer; }
.series-picker-trigger span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.series-picker-trigger:hover { border-color: var(--portal-line-strong); color: var(--portal-text); }
.series-picker-trigger.on { border-color: var(--portal-cyan-line); color: var(--portal-text-soft); background: var(--portal-cyan-soft); }
.series-picker-trigger.on strong { color: var(--portal-cyan); font-weight: 600; }
.series-picker-menu { position: absolute; top: 40px; z-index: 30; min-width: 260px; max-height: 320px; overflow: auto; padding: 6px; border: 1px solid var(--portal-line); border-radius: 10px; background: var(--portal-elevated); box-shadow: 0 10px 30px rgba(0, 0, 0, .18); display: grid; gap: 2px; }
.series-picker-menu button, .series-picker-manage { display: flex; align-items: center; gap: 8px; width: 100%; padding: 8px 10px; border: 0; border-radius: 6px; color: var(--portal-text-soft); background: transparent; font-size: 13px; text-align: left; cursor: pointer; text-decoration: none; }
.series-picker-menu button:hover, .series-picker-manage:hover { background: var(--portal-hover); }
.series-picker-menu i { width: 14px; flex: none; }
.series-picker-empty { padding: 8px 10px; color: var(--portal-faint); font-size: 12px; }
.series-picker-manage { margin-top: 4px; border-top: 1px solid var(--portal-line-soft); border-radius: 0 0 6px 6px; color: var(--portal-cyan); }
</style>
