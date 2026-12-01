/**
 * 脏标记传播（CANVAS_SOTA_ROADMAP 第 1 步）：上游变了，下游该知道。
 *
 * 语义：下游节点消费上游产出作为输入物料。上游**重新生成**或**参数被编辑**之后，
 * 所有下游后代节点的已有产出不再反映当前输入 → 标记「上游已更新」，下游重新生成后自动消失。
 *
 * - dirty 是**派生态**：不进文档结构，靠时间戳现场算（本文件是纯函数，不碰存储）；
 * - 锚点：下游最后一次生成成功时间（generation.updatedAt，服务端落、随画布文档持久化）
 *   vs 上游各祖先的 max(参数最后编辑时间 paramsEditedAt, 自己最后生成成功时间)；
 * - 文本节点的「参数」就是内容本身，编辑即物料变化，同一条规则天然覆盖；
 * - 从未成功生成过的节点不脏——没有产出就无所谓过期；
 * - 连线成环（画布允许）按访问集合断开，不会死循环。
 */

export type DirtyCheckNode = {
  id: string;
  data?: {
    paramsEditedAt?: number;
    generation?: { status?: string; updatedAt?: string };
  };
};

export type DirtyCheckEdge = { source: string; target: string };

/** 节点最后一次生成成功的服务端时间（ms epoch）；从未成功或未带时间戳返回 undefined。 */
export function successAt(node: DirtyCheckNode): number | undefined {
  const generation = node.data?.generation;
  if (generation?.status !== "success" || !generation.updatedAt) return undefined;
  const t = Date.parse(generation.updatedAt);
  return Number.isFinite(t) ? t : undefined;
}

/** 节点的「最后变化时间」：自己重生成与参数被编辑取晚者。没有过任何变化为 0（不会弄脏别人）。 */
function changeAt(node: DirtyCheckNode): number {
  let t = successAt(node) ?? 0;
  const edited = node.data?.paramsEditedAt;
  if (typeof edited === "number" && Number.isFinite(edited) && edited > t) t = edited;
  return t;
}

/**
 * 计算脏节点集合：存在任一祖先（沿边反向上溯）的最后变化时间晚于该节点最后生成成功时间。
 * 复杂度 O(N·(N+E))，画布节点量级（百级）下无所谓。
 */
export function computeDirtyNodeIds(
  nodes: readonly DirtyCheckNode[],
  edges: readonly DirtyCheckEdge[]
): Set<string> {
  const byId = new Map(nodes.map(node => [node.id, node]));
  const preds = new Map<string, string[]>();
  for (const edge of edges) {
    if (!preds.has(edge.target)) preds.set(edge.target, []);
    preds.get(edge.target)!.push(edge.source);
  }

  const dirty = new Set<string>();
  for (const node of nodes) {
    const generatedAt = successAt(node);
    if (generatedAt === undefined) continue;
    const seen = new Set([node.id]);
    const queue = [...(preds.get(node.id) ?? [])];
    let hit = false;
    while (queue.length && !hit) {
      const current = queue.shift()!;
      if (seen.has(current)) continue;
      seen.add(current);
      const ancestor = byId.get(current);
      if (!ancestor) continue;
      if (changeAt(ancestor) > generatedAt) {
        hit = true;
        break;
      }
      queue.push(...(preds.get(current) ?? []));
    }
    if (hit) dirty.add(node.id);
  }
  return dirty;
}
