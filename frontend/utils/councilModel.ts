/**
 * 【太行二开】评审会模型在模型目录里的代码（与后端 `internal/council/domain` 的 `ModelCode` 一致）。
 *
 * 单独一个小文件：画布节点（首屏包）要用它判断「这是不是评审会节点」，
 * 不能为此把整个 `utils/council.ts`（文案、切分、轮次摘要）拉进首屏包。
 */
export const COUNCIL_MODEL_CODE = "taihang_council";

/** 节点参数里的模型码是不是评审会。 */
export function councilIsCouncilModel(modelCode: unknown): boolean {
  return modelCode === COUNCIL_MODEL_CODE;
}
