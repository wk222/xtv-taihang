/**
 * 级联执行器（CANVAS_SOTA_ROADMAP 第 3 步）：一键把脏子图按拓扑序重跑。
 *
 * ComfyUI 记忆化增量执行的对应物：
 * - 只跑「脏了 / 从没成功过 / 失败过」的节点（planCascadeRuns），新鲜节点自动跳过——
 *   这也意味着**失败后重跑天然是断点续跑**：已成功的节点不进计划，从失败处接着来；
 * - 每个节点的请求在**轮到它那一刻**现构造（不是开跑前快照）——下游吃到的是上游刚出炉的产出；
 * - 上游失败或进了待批准 → 整条级联停住并报清位置，修好/批准后再点一次即可续跑。
 */
import { defineStore } from "pinia";
import { ElMessage } from "element-plus";
import { planCascadeRuns } from "~/utils/canvasCascade";
import { mergeMaterialReferences, operationForNode } from "~/utils/canvas";
import { generationQuantities } from "~/utils/paramLayout";
import { buildRequestInputs } from "~/utils/generationRequest";
import { isTerminalStatus } from "~/utils/asyncState";

/** 单个节点的最长等待：视频生成分钟级，给 15 分钟；超时按失败停链，用户排查后重跑 */
const NODE_TIMEOUT_MS = 15 * 60_000;
const POLL_MS = 1_500;

export const useCascadeStore = defineStore("cascade", () => {
  const running = ref(false);
  /** 正在跑/刚跑完的节点与进度，工具条按钮上做反馈 */
  const currentNodeId = ref("");
  const done = ref(0);
  const total = ref(0);

  function sleep(ms: number) {
    return new Promise(resolve => setTimeout(resolve, ms));
  }

  /** 等节点生成进入终态；待批准不是终态但作为「暂停信号」单独返回——级联不该干等人工动作 */
  async function waitOutcome(nodeId: string): Promise<"success" | "failed" | "awaiting_approval" | "timeout"> {
    const canvas = useCanvasStore();
    const deadline = Date.now() + NODE_TIMEOUT_MS;
    for (;;) {
      const node = canvas.nodes.find(item => item.id === nodeId);
      const status = node?.data.generation?.status ?? "";
      if (status === "awaiting_approval") return "awaiting_approval";
      if (isTerminalStatus(status)) return status === "success" ? "success" : "failed";
      if (Date.now() > deadline) return "timeout";
      await sleep(POLL_MS);
    }
  }

  async function run() {
    if (running.value) return;
    const canvas = useCanvasStore();
    const generation = useGenerationStore();
    const smartcuts = useSmartcuts();
    const plan = planCascadeRuns(canvas.nodes, canvas.edges);
    if (!plan.run.length) {
      ElMessage.info(plan.unrunnable.length
        ? "有节点待重跑但没选模型，先补齐模型选择"
        : "画布没有需要重跑的节点——所有生成都是新鲜的");
      return;
    }
    running.value = true;
    done.value = 0;
    total.value = plan.run.length;
    let failedAt = "";
    try {
      if (plan.unrunnable.length) {
        ElMessage.warning(`${plan.unrunnable.length} 个待重跑节点没选模型，已跳过`);
      }
      for (const nodeId of plan.run) {
        currentNodeId.value = nodeId;
        const node = canvas.nodes.find(item => item.id === nodeId);
        if (!node) continue;
        // ⚠️ 请求必须在这一刻现构造：输入里嵌着上游节点的产出引用，上游刚跑完才算数。
        //    开跑前统一快照的话，下游吃到的还是级联前的旧产出——等于白跑。
        const operation = operationForNode(node, canvas.edges);
        if (!operation) continue; // planner 已按同条件筛选，这里是类型收窄兜底
        const request = {
          projectId: canvas.projectId,
          nodeId,
          operation,
          modelCode: String(node.data.params.model ?? ""),
          params: mergeMaterialReferences(node.data.params, canvas.nodes, canvas.edges, nodeId),
          inputs: buildRequestInputs(node, canvas.nodes, canvas.edges, smartcuts.outputs.value),
          ...generationQuantities(node.data.nodeType, node.data.params)
        };
        try {
          await generation.generate(nodeId, request);
        } catch (cause) {
          failedAt = `${node.data.title || "节点"}：${cause instanceof Error ? cause.message : "受理失败"}`;
          break;
        }
        const outcome = await waitOutcome(nodeId);
        if (outcome !== "success") {
          const title = node.data.title || "节点";
          failedAt = outcome === "awaiting_approval"
            ? `「${title}」进入待批准——批准后重点级联即可续跑`
            : outcome === "timeout"
              ? `「${title}」等待超时，请检查生成服务后重跑`
              : `「${title}」生成失败——修好后重点级联即可从断点续跑`;
          break;
        }
        done.value += 1;
      }
    } finally {
      running.value = false;
      currentNodeId.value = "";
    }
    canvas.scheduleSave();
    if (failedAt) {
      ElMessage.error(`级联中止（已完成 ${done.value}/${total.value}）：${failedAt}`);
    } else {
      ElMessage.success(`级联完成：${done.value} 个节点已重新生成`);
    }
  }

  return { running, currentNodeId, done, total, run };
});
