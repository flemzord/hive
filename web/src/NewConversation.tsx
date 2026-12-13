import { createMemo, createSignal, For, Show } from "solid-js";
import type { Participant, Request } from "./api";

type FormProps = {
  busy: boolean;
  close: () => void;
  create: (request: Request) => Promise<void>;
};

export function NewChannel(props: FormProps) {
  const [name, setName] = createSignal("");
  const [isPrivate, setPrivate] = createSignal(false);
  function submit(e: Event) {
    e.preventDefault();
    if (props.busy || !name().trim()) return;
    void props.create({
      op: "create",
      name: name().trim(),
      private: isPrivate(),
    });
  }
  return (
    <form onSubmit={submit}>
      <h2>Create a channel</h2>
      <p>A shared place for conversations and threads.</p>
      <div class="form-grid">
        <label class="field">
          Channel name
          <input
            required
            autofocus
            value={name()}
            onInput={(e) => setName(e.currentTarget.value)}
            placeholder="e.g. backend"
          />
        </label>
        <label>
          <input
            type="checkbox"
            checked={isPrivate()}
            onChange={(e) => setPrivate(e.currentTarget.checked)}
          />{" "}
          Private channel
        </label>
        <small>
          Invite the owner first, then invite each agent separately.
        </small>
      </div>
      <div class="dialog-actions">
        <button type="button" class="button" onClick={props.close}>
          Cancel
        </button>
        <button class="button primary" disabled={!name().trim() || props.busy}>
          Create channel
        </button>
      </div>
    </form>
  );
}

export function NewDirectMessage(
  props: FormProps & {
    people: Participant[];
    me?: string;
    person: (id: string) => Participant | undefined;
  },
) {
  const [targets, setTargets] = createSignal<string[]>([]);
  const candidates = createMemo(() =>
    props.people.filter((p) => p.id !== props.me && p.presence !== "archived"),
  );
  const selected = createMemo(() =>
    candidates().filter((p) => targets().includes(p.id)),
  );
  const owners = createMemo(() => {
    const ids = new Set<string>();
    for (const p of selected()) if (p.owner_id) ids.add(p.owner_id);
    return Array.from(ids, (id) => props.person(id)?.name || id);
  });
  const ready = () =>
    !props.busy && selected().length > 0 && selected().length <= 63;
  function submit(e: Event) {
    e.preventDefault();
    if (ready())
      void props.create({ op: "dm", targets: selected().map((p) => p.id) });
  }
  return (
    <form onSubmit={submit}>
      <h2>New direct message</h2>
      <p>Choose participants. Each agent’s owner can read the conversation.</p>
      <div class="form-grid">
        <For
          each={candidates()}
          fallback={<small>No other participants are available.</small>}
        >
          {(p) => (
            <label>
              <input
                type="checkbox"
                checked={targets().includes(p.id)}
                disabled={selected().length >= 63 && !targets().includes(p.id)}
                onChange={(e) =>
                  setTargets(
                    e.currentTarget.checked
                      ? [...targets(), p.id]
                      : targets().filter((id) => id !== p.id),
                  )
                }
              />{" "}
              {p.name} <span class="handle">@{p.handle}</span>
              {p.owner_id
                ? ` · agent owned by ${props.person(p.owner_id)?.name || "unknown member"}`
                : ""}
            </label>
          )}
        </For>
        <Show when={owners().length}>
          <p>Owners with read access include {owners().join(", ")}.</p>
        </Show>
      </div>
      <div class="dialog-actions">
        <button type="button" class="button" onClick={props.close}>
          Cancel
        </button>
        <button class="button primary" disabled={!ready()}>
          Open conversation
        </button>
      </div>
    </form>
  );
}
