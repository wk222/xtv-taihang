import { beforeEach, describe, expect, it, vi } from "vitest";
import { ErrorCode } from "@tabtv/api-client";
import { gateHandleAcceptError } from "~/utils/gateAccept";

// 闸门 store 是动态引入的（不进画布首屏包）：替换模块本身。
const store = vi.hoisted(() => ({ onAcceptError: vi.fn(() => true) }));
vi.mock("~/stores/gate", () => ({ useGateStore: () => store }));

const apiError = (code: number) => Object.assign(new Error("x"), { data: { code } });

beforeEach(() => store.onAcceptError.mockClear());

describe("受理失败时的闸门处置", () => {
  it("同内容进行中（40990）：交给闸门 store，并返回它的结论", async () => {
    const notify = vi.fn();
    const cause = apiError(ErrorCode.GATE_DUPLICATE_LIVE);
    expect(await gateHandleAcceptError(cause, notify)).toBe(true);
    expect(store.onAcceptError).toHaveBeenCalledWith(cause, notify);

    store.onAcceptError.mockReturnValueOnce(false);
    expect(await gateHandleAcceptError(cause, notify)).toBe(false);
  });

  it("别的错误不碰闸门 store（也就不会为了一次普通失败去下载闸门代码）", async () => {
    for (const cause of [apiError(ErrorCode.QUOTA_EXCEEDED), apiError(ErrorCode.VERSION_CONFLICT), new Error("网络断了"), undefined]) {
      expect(await gateHandleAcceptError(cause, vi.fn())).toBe(false);
    }
    expect(store.onAcceptError).not.toHaveBeenCalled();
  });

  it("本地写死的 40990 与契约里的错误码一致（契约改了这里要跟着改）", () => {
    expect(ErrorCode.GATE_DUPLICATE_LIVE).toBe(40990);
  });
});
