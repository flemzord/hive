import { createSignal, Show } from "solid-js";
import type { Channel, RunAction } from "./api";

export function ChannelSettings(props: {
  channel: Channel;
  title: string;
  lastMessage?: string;
  writable: boolean;
  canManage: boolean;
  busy: boolean;
  run: RunAction;
  close: () => void;
  deselect: () => void;
}) {
  const [draft, setDraft] = createSignal<string>();
  const current = () => props.channel.retention_days?.toString() ?? "";
  const days = () => draft() ?? current();
  const valid = () =>
    days() === "" ||
    (Number.isInteger(Number(days())) &&
      Number(days()) >= 0 &&
      Number(days()) <= 365000);
  async function saveRetention(e: Event) {
    e.preventDefault();
    if (props.busy || !valid() || days() === current()) return;
    const value = days();
    const saved = await props.run({
      op: "retention",
      channel: props.channel.id,
      ...(value !== "" ? { retention_days: Number(value) } : {}),
    });
    if (saved && days() === value) setDraft(undefined);
  }
  function leaveOrArchive(op: "leave" | "archive") {
    const prompt =
      op === "archive" ? "Archive this channel?" : "Leave this conversation?";
    if (confirm(prompt))
      void props.run({ op, channel: props.channel.id }, () => {
        props.close();
        props.deselect();
      });
  }
  return (
    <>
      <h2>Settings for {props.title}</h2>
      <p>These settings apply to this conversation.</p>
      <div class="form-grid">
        <Show when={props.writable}>
          <label class="field">
            Notifications
            <select
              value={props.channel.level || "default"}
              disabled={props.busy}
              onChange={(e) =>
                props.run({
                  op: "subscribe",
                  channel: props.channel.id,
                  level: e.currentTarget.value,
                })
              }
            >
              <option value="default">Default</option>
              <option value="all">All messages</option>
              <option value="mentions">Mentions only</option>
              <option value="none">None</option>
            </select>
          </label>
        </Show>
        <button
          class="button"
          disabled={!props.lastMessage || props.busy}
          onClick={() =>
            props.run({
              op: "mark",
              channel: props.channel.id,
              message: props.lastMessage,
            })
          }
        >
          Mark as read
        </button>
        <Show when={props.canManage}>
          <form class="form-grid" onSubmit={saveRetention}>
            <label class="field">
              Retention in days
              <input
                type="number"
                min="0"
                max="365000"
                step="1"
                value={days()}
                onInput={(e) => setDraft(e.currentTarget.value)}
                placeholder="Inherit"
              />
            </label>
            <small>
              Leave blank to use the workspace policy. Set 0 to keep messages
              indefinitely. Shorter periods can delete existing messages.
            </small>
            <button
              type="submit"
              class="button"
              disabled={days() === current() || props.busy || !valid()}
            >
              Save retention
            </button>
          </form>
          <button
            class="button danger"
            disabled={props.busy}
            onClick={() => leaveOrArchive("archive")}
          >
            Archive channel
          </button>
        </Show>
        <Show when={props.writable && props.channel.kind !== "dm"}>
          <button
            class="button"
            disabled={props.busy}
            onClick={() => leaveOrArchive("leave")}
          >
            Leave conversation
          </button>
        </Show>
      </div>
      <div class="dialog-actions">
        <button class="button" onClick={props.close}>
          Close
        </button>
      </div>
    </>
  );
}
