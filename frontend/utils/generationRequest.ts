/**
 * 生成请求输入装配（CANVAS_SOTA_ROADMAP 第 3 步·级联执行的地基）。
 *
 * 原本这段逻辑长在 ParamPanel.requestInputs 里，只有面板能用；级联执行器要在
 * 没有面板的情况下构造同一份输入，于是提取成纯函数——**连线输入 → 上传参考 → 角色**
 * 的顺序与 order 顺延规则必须只有这一份（角标按 order 定，重号就错位）。
 */
import type { CanvasEdge, CanvasNode } from "~/types/canvas";
import { canvasRoleCharacters, generationInputs, referenceResources, type GenerationInput } from "~/utils/canvas";

/**
 * 节点的完整生成输入：连线输入在前，上传的参考排其后，角色再后。
 * 已作为上传参考在列的图不再重复占角色角标（上游会白收两张一样的图）。
 */
export function buildRequestInputs(
  node: Pick<CanvasNode, "id" | "data">,
  nodes: CanvasNode[],
  edges: CanvasEdge[],
  smartcutOutputs: Readonly<Record<string, string>> = {}
): GenerationInput[] {
  const inputs = generationInputs(nodes, edges, node.id, smartcutOutputs);
  for (const reference of referenceResources(node.data.params.reference)) {
    inputs.push({
      // ⚠️ 受理侧认 `kind`（老后端 `type`）与 `sourceNodeId`（老后端 `nodeId`）——写错字段名
      //    不报字段错，报的是「输入类型非法」，指向输入内容而不是字段名。
      kind: reference.type,
      sourceNodeId: node.id,
      order: inputs.length + 1,
      referenceId: reference.id
    });
  }
  for (const character of canvasRoleCharacters(node.data.params.roleLib)) {
    if (inputs.some(input => input.referenceId === character.mediaId)) continue;
    inputs.push({ kind: "image", sourceNodeId: node.id, order: inputs.length + 1, referenceId: character.mediaId });
  }
  return inputs;
}
