import {
  createMemo,
  Loading,
  Errored,
  createSignal,
  For,
  Show,
  untrack,
} from "solid-js";
import { Plus, X } from "@lucide/solid";
import { action, type Message, type Participant, type RunAction } from "./api";
import { displayTime } from "./format";
import "./labels.css";

export type Pair = [string, string];

function parseFilter(filter: string): Pair {
  const pos = filter.indexOf("=");
  return pos < 0 ? [filter, ""] : [filter.slice(0, pos), filter.slice(pos + 1)];
}

export function labelError(rows: Pair[], filter = false) {
  const keys = new Set<string>();
  for (const [key, value] of rows) {
    if (!/^[a-z0-9][a-z0-9_.-]{0,63}$/.test(key) || key.startsWith("hive."))
      return "Use a lowercase key of up to 64 characters, starting with a letter or digit. The hive. prefix is reserved.";
    if (!filter && keys.has(key))
      return `The key “${key}” already has a value.`;
    keys.add(key);
    if (filter && !value) continue;
    if (
      !value.trim() ||
      /\p{Cc}/u.test(value) ||
      new TextEncoder().encode(value).length > 256
    )
      return "Enter a nonblank value of up to 256 bytes without control characters.";
  }
}

export function LabelFields(props: {
  rows: Pair[];
  change: (rows: Pair[]) => void;
  filter?: boolean;
}) {
  const update = (index: number, row: Pair) =>
    props.change(props.rows.map((v, i) => (i === index ? row : v)));
  return (
    <div class="label-fields">
      <For keyed={false} each={props.rows}>
        {(row, index) => (
          <div class="label-pair">
            <input
              aria-label={`Label key ${index + 1}`}
              placeholder="Key"
              autocapitalize="off"
              value={row()[0]}
              onInput={(e) => update(index, [e.currentTarget.value, row()[1]])}
            />
            <span>=</span>
            <input
              aria-label={`Label value ${index + 1}`}
              placeholder={props.filter ? "Any value" : "Value"}
              value={row()[1]}
              onInput={(e) => update(index, [row()[0], e.currentTarget.value])}
            />
            <button
              type="button"
              class="icon-button"
              aria-label={`Remove label ${index + 1}`}
              onClick={() =>
                props.change(props.rows.filter((_, i) => i !== index))
              }
            >
              <X size={15} />
            </button>
          </div>
        )}
      </For>
      <button
        type="button"
        class="text-button"
        disabled={props.rows.length >= 16}
        onClick={() => props.change([...props.rows, ["", ""]])}
      >
        <Plus size={16} /> {props.filter ? "Add filter" : "Add label"}
      </button>
    </div>
  );
}

export function LabelDialog(props: {
  message?: Message;
  writable: boolean;
  person: (id: string) => Participant | undefined;
  filters: string[];
  apply: (filters: string[]) => void;
  busy: boolean;
  run: RunAction;
  close: () => void;
}) {
  // Snapshot the initial values. A refresh during an edit must not change its preconditions.
  const message = untrack(() => props.message);
  const integration = () =>
    message && props.person(message.author_id)?.role === "integration";
  const editable = () => props.writable && !integration();
  const original = untrack(
    () => new Map(Object.entries(message?.labels || {})),
  );
  const initial = message
    ? [...original]
    : untrack(() => props.filters.map(parseFilter));
  const [rows, setRows] = createSignal<Pair[]>(
    initial.length ? initial : [["", ""]],
  );
  const [error, setError] = createSignal("");
  const [showHistory, setShowHistory] = createSignal(false);
  const history = createMemo(async () => {
    if (!showHistory() || !message) return [];
    const result = await action({
      op: "label_history",
      channel: message.channel_id,
      message: message.id,
    });
    return result.label_history ?? [];
  });
  function submit(e: Event) {
    e.preventDefault();
    if (props.busy) return;
    const entries = rows().filter(([key, value]) => key || value);
    const invalid = labelError(entries, !message);
    if (invalid) return setError(invalid);
    if (!message) {
      props.apply([
        ...new Set(
          entries.map(([key, value]) => (value ? key + "=" + value : key)),
        ),
      ]);
      return;
    }
    if (!editable()) return;
    const current = new Map(entries);
    const changes = entries.filter(
      ([key, value]) => original.get(key) !== value,
    );
    const unset = [...original.keys()].filter((key) => !current.has(key));
    if (!changes.length && !unset.length) return props.close();
    void props.run(
      {
        op: "label",
        channel: message.channel_id,
        message: message.id,
        labels: Object.fromEntries(changes),
        unset,
        if_labels: Object.fromEntries(
          [...original].filter(([key, value]) => current.get(key) !== value),
        ),
        if_unset: changes
          .filter(([key]) => !original.has(key))
          .map(([key]) => key),
      },
      props.close,
    );
  }
  return (
    <form class="label-dialog" onSubmit={submit}>
      <h2>{message ? "Message labels" : "Filter by label"}</h2>
      <p>
        {message
          ? integration()
            ? `${props.person(message.author_id)?.name} sets these labels. They are read-only.`
            : "Labels apply to this message only."
          : "Leave a value empty to match any value. Different keys must all match. Repeat a key to allow several values."}
      </p>
      <Show
        when={!message || editable()}
        fallback={
          <For each={initial}>
            {([key, value]) => (
              <div>
                {key}={value}
              </div>
            )}
          </For>
        }
      >
        <LabelFields
          rows={rows()}
          change={(next) => {
            setRows(next);
            setError("");
          }}
          filter={!message}
        />
      </Show>
      <Show when={error()}>
        <div role="alert" class="notice">
          {error()}
        </div>
      </Show>
      <Show when={message}>
        <details
          class="label-history"
          onToggle={(e) => setShowHistory(e.currentTarget.open)}
        >
          <summary>Label history</summary>
          <Show when={showHistory()}>
            <Errored fallback={(err) => <p role="alert">{String(err())}</p>}>
              <Loading fallback="Loading…">
                <For each={history()} fallback="No label changes yet.">
                  {(change) => (
                    <div>
                      <strong>
                        {props.person(change.actor_id)?.name ??
                          "Unknown participant"}
                      </strong>
                      <time datetime={change.created_at}>
                        {displayTime(change.created_at)}
                      </time>
                      <div>
                        <b>{change.key}</b> {change.before || "Unset"} →{" "}
                        {change.after || "Removed"}
                      </div>
                    </div>
                  )}
                </For>
              </Loading>
            </Errored>
          </Show>
        </details>
      </Show>
      <div class="dialog-actions">
        <button type="button" class="button" onClick={props.close}>
          Close
        </button>
        <Show when={!message || editable()}>
          <button type="submit" class="button primary" disabled={props.busy}>
            {message ? "Save labels" : "Apply filters"}
          </button>
        </Show>
      </div>
    </form>
  );
}
