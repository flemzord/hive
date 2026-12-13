import { afterEach, describe, expect, it, vi } from "vitest";
import { action } from "./api";
afterEach(() => vi.unstubAllGlobals());
describe("API contract", () => {
  it("sends a JSON action and returns the result", async () => {
    const fetch = vi
      .fn()
      .mockResolvedValue({ ok: true, json: async () => ({ channels: [] }) });
    vi.stubGlobal("fetch", fetch);
    expect(await action({ op: "state" })).toEqual({ channels: [] });
    expect(fetch).toHaveBeenCalledWith(
      "/api/v1/action",
      expect.objectContaining({ method: "POST", body: '{"op":"state"}' }),
    );
  });
  it("shows the server message when a request is rejected", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: false,
        json: async () => ({ code: "forbidden", message: "Access denied" }),
      }),
    );
    await expect(action({ op: "state" })).rejects.toThrow("Access denied");
  });
});
