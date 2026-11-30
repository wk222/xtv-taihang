<script setup lang="ts">
/**
 * 【太行二开】工作台：`/video/workbench/{projectId}?session={sessionId}`
 * 左：Agent 对话（与全屏对话页同一个面板组件）；右：实时画布（iframe 嵌入画布页，智能体写一个节点右边就长一个）。
 *
 * 为什么用 iframe：画布 store / 自动保存 / 实时订阅都是全局的，在同一个文档里再开一份会和对话页互相踩
 * （对话页故意不碰画布 store，见 chat/[projectId].vue 的说明）。iframe 是独立文档，等于“另一个标签页”，
 * 画布本来就支持多端协作（版本化 ops），所以不需要只读，也不用改上游的画布页。
 * 嵌入态的收拾（去掉画布自带的 Agent 面板）在 plugins/10.embed.client.ts。
 *
 * 入口：middleware/taihang-workbench.global.ts 把全屏对话页和“带会话的画布页”重定向到这里；
 * 顶栏「关闭分屏」写本地偏好后回到上游页面。
 */
import type { components } from "@xtv/api-client";
import { ArrowUpRight, Brain, ChevronLeft, FolderOpen, History, LayoutGrid, LoaderCircle, Maximize2, PanelLeftClose, Plus, SlidersHorizontal, Sparkles } from "@lucide/vue";
import AgentPanel from "~/components/agent/panel/AgentPanel.vue";
import { AGENT_PANEL_BRIDGE } from "~/utils/agentPanelBridge";
import { onHostEvent } from "~/utils/desktopBridge";
import { parseNodeParam, parseSessionParam } from "~/utils/agentChat";
import { classicCanvasPath, classicChatPath, clampSplit, embedCanvasPath, readSplit, workbenchPath, writeSplit, writeWorkbenchPref } from "~/utils/workbench";

definePageMeta({});

type ProjectResponse = Pick<components["schemas"]["Project"], "id" | "name">;

const route = useRoute();
const router = useRouter();
const agent = useAgentStore();

const projectId = String(route.params.projectId);
const projectName = ref("");
const ready = ref(false);
const error = ref("");
let unmounted = false;

// ---------------------------------------------------------------- 画布 iframe

/** 右侧画布的定位节点：初始来自 `?node=`，面板里点「画布」会换一批（换 iframe 地址，画布页重载后平移选中）。 */
const focusNodes = ref<string[]>(parseNodeParam(route.query.node));
const canvasSrc = computed(() => embedCanvasPath(projectId, focusNodes.value));
const frameLoaded = ref(false);

provide(AGENT_PANEL_BRIDGE, {
  canvasLoaded: false,
  locate: (nodeIds: string[]) => {
    if (!nodeIds.length) return 0;
    focusNodes.value = nodeIds;
    frameLoaded.value = false;
    return nodeIds.length;
  },
  focusCanvas: () => undefined
});

// ---------------------------------------------------------------- 分栏

const split = ref(readSplit(import.meta.client ? localStorage : undefined));
const dragging = ref(false);
const bodyRef = ref<HTMLElement>();

function startDrag(event: PointerEvent) {
  const body = bodyRef.value;
  if (!body) return;
  event.preventDefault();
  dragging.value = true;
  const rect = body.getBoundingClientRect();
  const move = (e: PointerEvent) => { split.value = clampSplit((e.clientX - rect.left) / rect.width); };
  const up = () => {
    dragging.value = false;
    writeSplit(localStorage, split.value);
    window.removeEventListener("pointermove", move);
    window.removeEventListener("pointerup", up);
  };
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", up);
}

function resetSplit() {
  split.value = clampSplit(readSplit(undefined));
  writeSplit(localStorage, split.value);
}

// ---------------------------------------------------------------- 顶栏

const sessionTitle = computed(() => agent.current?.session.title || (agent.currentId ? "" : "新会话"));
const classicCanvas = computed(() => classicCanvasPath(projectId, agent.currentId));

function closeSplit() {
  writeWorkbenchPref(localStorage, false);
  void navigateTo(classicChatPath(projectId, agent.currentId));
}

// ---------------------------------------------------------------- 适应画面

const frameRef = ref<HTMLIFrameElement>();

/** 让右侧画布「适合屏幕」：向 iframe 发画布自己的快捷键（Ctrl+0），不碰它的内部状态；同源所以能直接发。 */
function fitCanvas() {
  const win = frameRef.value?.contentWindow;
  if (!win || !frameLoaded.value) return;
  // 用 iframe 自己的 KeyboardEvent 构造器：跨文档的事件对象，监听方做 instanceof 判断才不出错。
  const FrameKeyboardEvent = (win as unknown as { KeyboardEvent: typeof KeyboardEvent }).KeyboardEvent;
  win.dispatchEvent(new FrameKeyboardEvent("keydown", { key: "0", code: "Digit0", ctrlKey: true, bubbles: true, cancelable: true }));
}

function tidyCanvas() {
  const win = frameRef.value?.contentWindow;
  if (!win || !frameLoaded.value) return;
  const FrameKeyboardEvent = (win as unknown as { KeyboardEvent: typeof KeyboardEvent }).KeyboardEvent;
  win.dispatchEvent(new FrameKeyboardEvent("keydown", { key: "F", code: "KeyF", altKey: true, shiftKey: true, bubbles: true, cancelable: true }));
}

function onFrameLoad() {
  frameLoaded.value = true;
  // 带了 ?node= 的是「定位到这几个节点」，不要再被整体适配盖掉。
  if (!focusNodes.value.length) setTimeout(fitCanvas, 1200);
}

// 智能体这一轮干完（正在运行 → 空闲）：新长出来的节点可能在视野外，整体适配一次。
watch(() => agent.anyWorking, (working, was) => {
  if (was && !working) setTimeout(fitCanvas, 800);
});

useHead(() => ({ title: projectName.value ? `${projectName.value} · 工作台` : "工作台" }));

/** 地址栏跟着当前会话走（刷新后还是这个会话）；只改地址不改数据。 */
watch(() => agent.currentId, (id) => {
  if (!ready.value || unmounted) return;
  if ((parseSessionParam(route.query.session) ?? "") === id) return;
  void router.replace(workbenchPath(projectId, { sessionId: id }));
});

// 把宿主推来的实时事件原样转给右侧画布（iframe 收不到宿主事件，见 plugins/10.embed.client.ts）。
let offHost: (() => void) | null = null;

onMounted(async () => {
  offHost = onHostEvent((topic, payload) => {
    frameRef.value?.contentWindow?.postMessage({ tt: "host-event", topic, payload }, location.origin);
  });
  try {
    const project = await useApi()<ProjectResponse>(`/projects/${projectId}`);
    if (unmounted) return;
    projectName.value = project.name ?? "";
    ready.value = true;
    void agent.openProject(projectId, parseSessionParam(route.query.session)).catch(() => undefined);
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : "项目加载失败";
  }
});

onBeforeUnmount(() => {
  unmounted = true;
  offHost?.();
  agent.closeProject();
});
</script>

<template>
  <ClientOnly>
    <div v-if="ready" class="wb-page">
      <div ref="bodyRef" class="wb-body" :class="{ dragging }">
        <section class="wb-chat" :style="{ flexBasis: `${split * 100}%` }">
          <AgentPanel layout="page">
            <template #topbar="{ openMemory, openHistory, openFiles, openPrefs, newSession, filesOpen, memoryOpen, historyOpen }">
              <header class="wb-topbar">
                <div class="wb-left">
                  <NuxtLink to="/create" class="wb-pill wb-home" title="返回首页"><ChevronLeft :size="15" />首页</NuxtLink>
                  <NuxtLink to="/create" class="wb-mark" title="返回首页"><img class="aitv-mark" src="/brand/logo-mark.png" alt="xtv" draggable="false"></NuxtLink>
                  <span class="wb-project" :title="projectName">{{ projectName || '未命名项目' }}</span>
                  <span v-if="sessionTitle" class="wb-session" :title="sessionTitle">
                    <LoaderCircle v-if="agent.anyWorking" :size="12" class="spin" />
                    <Sparkles v-else :size="12" />{{ sessionTitle }}
                  </span>
                  <button type="button" class="wb-icon" title="新建会话（正在运行的会话不受影响）" aria-label="新建会话" @click="newSession()"><Plus :size="17" /></button>
                </div>
                <div class="wb-right">
                  <button type="button" class="wb-pill" :class="{ active: filesOpen }" @click="openFiles()"><FolderOpen :size="14" />对话文件</button>
                  <button type="button" class="wb-icon" title="创作偏好（本会话的模型与参数）" aria-label="创作偏好" @click="openPrefs()"><SlidersHorizontal :size="16" /></button>
                  <button type="button" class="wb-icon" :class="{ active: memoryOpen }" title="项目记忆" aria-label="项目记忆" @click="openMemory()"><Brain :size="16" /></button>
                  <button type="button" class="wb-icon" :class="{ active: historyOpen }" title="历史会话" aria-label="历史会话" @click="openHistory()">
                    <History :size="16" /><i v-if="agent.anyAwaiting" class="agent-red-dot" />
                  </button>
                </div>
              </header>
            </template>
          </AgentPanel>
        </section>

        <div class="wb-splitter" title="拖动调整宽度，双击恢复默认" @pointerdown="startDrag" @dblclick="resetSplit" />

        <section class="wb-canvas">
          <div class="wb-canvas-bar">
            <span class="wb-canvas-title">画布 · 实时预览</span>
            <span class="wb-canvas-actions">
              <button type="button" class="wb-pill" title="按连线方向自动分列排布（Alt+Shift+F）" @click="tidyCanvas()"><LayoutGrid :size="14" />整理画布</button>
              <button type="button" class="wb-pill" title="适应画面（Ctrl+0）" @click="fitCanvas()"><Maximize2 :size="14" />适应画面</button>
              <NuxtLink :to="classicCanvas" class="wb-pill" title="全屏打开画布（上游画布页，带对话栏）">全屏画布<ArrowUpRight :size="14" /></NuxtLink>
              <button type="button" class="wb-pill" title="关闭分屏，回到全屏对话页（不想用工作台时用；想回首页点左上角「首页」）" @click="closeSplit()"><PanelLeftClose :size="14" />关闭分屏</button>
            </span>
          </div>
          <div class="wb-frame-wrap">
            <iframe :key="canvasSrc" ref="frameRef" class="wb-frame" :class="{ 'no-pointer': dragging }" :src="canvasSrc" title="画布实时预览" @load="onFrameLoad" />
            <div v-if="!frameLoaded" class="wb-frame-loading"><span class="status-ring" />正在载入画布</div>
          </div>
        </section>
      </div>
    </div>
    <main v-else class="canvas-loading"><span class="status-ring" /><strong>{{ error || '正在载入工作台' }}</strong><NuxtLink v-if="error" to="/video/projects">返回项目</NuxtLink></main>
  </ClientOnly>
</template>

<style scoped>
.wb-page { width: 100vw; height: 100vh; display: flex; overflow: hidden; color: var(--canvas-text); background: var(--canvas-bg); }
.wb-body { flex: 1; min-width: 0; display: flex; }
.wb-chat { flex: 0 0 auto; min-width: 0; display: flex; overflow: hidden; }
.wb-chat :deep(.agent-panel.is-page) { flex: 1; min-width: 0; background: var(--canvas-bg); --agent-page-col: 720px; }
.wb-splitter { flex: none; width: 6px; margin: 0 -3px; z-index: 5; cursor: col-resize; background: transparent; }
.wb-splitter:hover, .wb-body.dragging .wb-splitter { background: var(--canvas-line-strong); }
.wb-body.dragging { user-select: none; }

.wb-canvas { flex: 1; min-width: 0; display: flex; flex-direction: column; border-left: 1px solid var(--canvas-line); }
.wb-canvas-bar { height: 52px; flex: none; display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 0 14px; border-bottom: 1px solid var(--canvas-line); }
.wb-canvas-title { color: var(--canvas-muted); font-size: 12px; }
.wb-canvas-actions { display: inline-flex; align-items: center; gap: 6px; }
.wb-frame-wrap { position: relative; flex: 1; min-height: 0; }
.wb-frame { width: 100%; height: 100%; border: 0; display: block; background: var(--canvas-bg); }
.wb-frame.no-pointer { pointer-events: none; }
.wb-frame-loading { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; gap: 10px; color: var(--canvas-muted); font-size: 13px; background: var(--canvas-bg); pointer-events: none; }

.wb-topbar { height: 52px; flex: none; display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 0 12px; }
.wb-left, .wb-right { min-width: 0; display: flex; align-items: center; gap: 6px; }
.wb-right { flex: none; }
.wb-home { flex: none; padding-left: 6px; }
.wb-mark { display: grid; place-items: center; margin-right: 4px; text-decoration: none; }
.wb-project { max-width: 160px; overflow: hidden; border: 1px solid var(--canvas-line-strong); border-radius: 8px; padding: 5px 12px; color: var(--cv-n90); font-size: 13px; font-weight: 550; text-overflow: ellipsis; white-space: nowrap; }
.wb-session { min-width: 0; max-width: 160px; display: inline-flex; align-items: center; gap: 4px; overflow: hidden; color: var(--canvas-muted); font-size: 12px; text-overflow: ellipsis; white-space: nowrap; }
.wb-session :deep(svg) { flex: none; color: var(--canvas-cyan); }
.wb-icon { position: relative; width: 30px; height: 30px; display: grid; place-items: center; border: 0; border-radius: 7px; color: var(--cv-n80); background: transparent; cursor: pointer; }
.wb-icon:hover, .wb-icon.active { color: var(--canvas-text); background: var(--canvas-raised); }
.wb-icon .agent-red-dot { position: absolute; top: 4px; right: 4px; width: 6px; height: 6px; }
.wb-pill { height: 28px; display: inline-flex; align-items: center; gap: 5px; border: 0; border-radius: 7px; padding: 0 10px; color: var(--cv-n90); background: var(--canvas-raised); font: inherit; font-size: 12px; text-decoration: none; white-space: nowrap; cursor: pointer; }
.wb-pill:hover, .wb-pill.active { color: var(--canvas-text); background: var(--cv-tint-10, var(--canvas-raised)); }
</style>
