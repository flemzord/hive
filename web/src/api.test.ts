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

  it("hides retired conversations and their notifications from older servers", async () => {
    const channels = ["public", "private", "dm"].map((kind) => ({
      id: kind,
      name: kind,
      kind,
      unread: 1,
    }));
    const notifications = channels.map((channel) => ({
      id: channel.id,
      kind: "mention",
      message: { channel_id: channel.id },
    }));
    vi.stubGlobal("fetch", async () =>
      Response.json({ channels, notifications }),
    );

    const state = await action({ op: "state" });
    expect(state.channels).toEqual(channels.slice(0, 2));
    expect(state.notifications).toEqual(notifications.slice(0, 2));
  });
});
