import { errorCode } from "~/utils/asyncState";

/** 受理时「同内容已在进行中」的业务码（`ErrorCode.GATE_DUPLICATE_LIVE`，见 internal/gate）。 */
const GATE_DUPLICATE_LIVE = 40990;

/**
 * 【太行二开】受理失败时调用：若是「同内容进行中」就交给闸门 store 处置（提示 + 打开那个任务的审批对话框），
 * 返回 true 表示已处理，调用方不必再报错。其余错误返回 false，由调用方照常处理。
 *
 * ⚠️ 单独成文件、动态引入 `stores/gate`：调用方（ParamPanel）在画布页首屏包里，闸门代码要按需加载
 *    （包体上限见 scripts/director-bundle-check.mjs）。为了零成本，先在这里用一个数字判断，不是该错误就不下载闸门代码。
 */
export async function gateHandleAcceptError(cause: unknown, notify: (message: string) => void): Promise<boolean> {
  if (errorCode(cause) !== GATE_DUPLICATE_LIVE) return false;
  const { useGateStore } = await import("~/stores/gate");
  return useGateStore().onAcceptError(cause, notify);
}
