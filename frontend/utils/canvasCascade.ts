/**
 * 级联执行规划（CANVAS_SOTA_ROADMAP 第 3 步）：一键把脏子图按拓扑序重跑。
 *
 * ComfyUI 的记忆化增量执行对应物：只跑「脏了或从没成功过」的节点，
 * 上游永远在下游之前跑完——下游吃到的输入是新鲜的。
 * 本文件只有规划（纯函数），执行循环在 stores/cascade.ts。
 */
import type { CanvasEdge, CanvasNode } from "~/types/canvas";
import { computeDirtyNodeIds, successAt } from "~/utils/canvasDirty";
import { operationForNode } from "~/utils/canvas";

/**
 * 自脏：参数编辑晚于最后成功生成——节点自己的产出已不反映自己的参数。
 * 徽标语义（computeDirtyNodeIds）只看祖先是对的（「上游已更新」不说自己），
 * 但级联执行要重跑的是「产出与意图不一致」的节点，自己编辑过自己也算。
 */
function selfStale(node: CanvasNode): boolean {
  const succeeded = successAt(node);
  const edited = node.data.paramsEditedAt;
  return succeeded !== undefined && typeof edited === "number" && edited > succeeded;
}

/**
 * 可跑判据：有操作、选了模型。导演台/智能剪辑这类非生成节点天然不满足
 * （没有 model 参数与生成操作），不需要单独的 kind 判断。
 */
function runnable(node: CanvasNode, edges: readonly CanvasEdge[]): boolean {
  if (!operationForNode(node, edges)) return false;
  const model = node.data.params.model;
  return typeof model === "string" && model.length > 0;
}

/**
 * 节点深度 = 沿边上溯的最长路径（环用迭代上限截断，深度值仍保证
 * 「无环部分的上游 < 下游」）。级联只需成对的先后关系，深度序即拓扑序。
 */
export function cascadeDepths(nodes: readonly CanvasNode[], edges: readonly CanvasEdge[]): Map<string, number> {
  const depths = new Map<string, number>(nodes.map(node => [node.id, 0]));
  const upstreamOf = new Map<string, string[]>();
  for (const edge of edges) {
    const list = upstreamOf.get(edge.target) ?? [];
    list.push(edge.source);
    upstreamOf.set(edge.target, list);
  }
  // 最长路径迭代收敛：节点数上界保证无环图收敛；有环时环内节点停在上界，
  // 相对顺序退化但不死循环
  for (let round = 0; round <= nodes.length; round++) {
    let changed = false;
    for (const node of nodes) {
      for (const source of upstreamOf.get(node.id) ?? []) {
        const candidate = (depths.get(source) ?? 0) + 1;
        if (candidate > (depths.get(node.id) ?? 0)) {
          depths.set(node.id, candidate);
          changed = true;
        }
      }
    }
    if (!changed) break;
  }
  return depths;
}

export type CascadePlan = {
  /** 按拓扑序排好的待跑节点：上游一定在下游之前 */
  run: string[];
  /** 不可跑但被标脏的节点（没选模型/没有操作）——执行器跳过并提示 */
  unrunnable: string[];
};

/**
 * 规划一次级联：脏的 + 从没成功过的生成节点，按深度序输出。
 * 已新鲜（不脏且上次成功）的节点不进计划——这是与「全图重跑」的本质区别。
 */
export function planCascadeRuns(nodes: readonly CanvasNode[], edges: readonly CanvasEdge[]): CascadePlan {
  const dirty = computeDirtyNodeIds(nodes, edges);
  const depths = cascadeDepths(nodes, edges);
  const stale = nodes.filter((node) => {
    const generation = node.data.generation;
    return dirty.has(node.id) || generation?.status !== "success" || selfStale(node);
  });
  const run: string[] = [];
  const unrunnable: string[] = [];
  for (const node of stale) {
    if (runnable(node, edges)) run.push(node.id);
    else if (dirty.has(node.id)) unrunnable.push(node.id);
  }
  run.sort((a, b) => (depths.get(a) ?? 0) - (depths.get(b) ?? 0));
  return { run, unrunnable };
}
