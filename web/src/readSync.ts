import { onCleanup } from "solid-js";
import { action, type Channel, type Message, type Notification } from "./api";

interface ReadingView {
  channel: Channel;
  latest?: Message;
  notifications?: Notification[];
  channelPanel?: HTMLElement;
  threadPanel?: HTMLElement;
}

// History is fetched even in hidden tabs. Only sync rendered message text
// after Solid has updated the DOM and restored the scroll position.
export function createReadSync(
  current: () => ReadingView | undefined,
  refresh: () => Promise<void>,
  report: (message: string) => void,
) {
  let frame = 0;
  let disposed = false;
  const checked = new WeakMap<HTMLElement, string>();
  const marking = new Set<string>();

  async function sync() {
    frame = 0;
    if (document.visibilityState !== "visible") return;
    const view = current();
    if (!view) return;
    const {
      channel,
      latest,
      notifications = [],
      channelPanel,
      threadPanel,
    } = view;
    const waiting = new Set(notifications.map((n) => n.message.id));
    const visible = new Map<string, HTMLElement>();
    let cursor: string | undefined;
    for (const panel of [channelPanel, threadPanel]) {
      if (
        !panel?.isConnected ||
        !panel.clientHeight ||
        getComputedStyle(panel).visibility !== "visible"
      )
        continue;
      if (
        panel === channelPanel &&
        channel.unread &&
        latest?.channel_id === channel.id &&
        channel.read_until !== latest.id &&
        !marking.has(latest.id) &&
        panel.scrollHeight - panel.clientHeight - panel.scrollTop <= 1 &&
        panel.querySelector(":scope > article")
      ) {
        cursor = latest.id;
      }
      if (!waiting.size) continue;
      const bounds = panel.getBoundingClientRect();
      for (const row of panel.querySelectorAll<HTMLElement>(
        ":scope > article > .message-body > [data-message-id]",
      )) {
        const id = row.dataset.messageId!;
        // State contains only the oldest 100 notifications. On a full page
        // ask the server about other visible messages in the same batch.
        if (
          checked.get(row) === id ||
          (notifications.length < 100 && !waiting.has(id))
        )
          continue;
        const text = row.getBoundingClientRect();
        const overlap =
          Math.min(text.bottom, bounds.bottom, window.innerHeight) -
          Math.max(text.top, bounds.top, 0);
        if (overlap > 0 && overlap >= Math.min(24, text.height))
          visible.set(id, row);
      }
    }
    if (!cursor && !visible.size) return;
    if (cursor) marking.add(cursor);
    for (const [id, row] of visible) checked.set(row, id);
    try {
      await action({
        op: visible.size ? "seen" : "mark",
        channel: channel.id,
        message: cursor,
        message_ids: visible.size ? [...visible.keys()] : undefined,
      });
      if (!disposed) await refresh();
    } catch (error) {
      for (const row of visible.values()) checked.delete(row);
      if (!disposed) report((error as Error).message);
    } finally {
      if (cursor) marking.delete(cursor);
    }
  }

  function schedule() {
    if (!frame) frame = requestAnimationFrame(sync);
  }
  document.addEventListener("visibilitychange", schedule);
  window.addEventListener("scroll", schedule, true);
  window.addEventListener("resize", schedule);
  onCleanup(() => {
    disposed = true;
    cancelAnimationFrame(frame);
    document.removeEventListener("visibilitychange", schedule);
    window.removeEventListener("scroll", schedule, true);
    window.removeEventListener("resize", schedule);
  });
  return schedule;
}
