import { createMemo, createSignal, For, Show } from "solid-js";
import type { Channel, Participant, RunAction } from "./api";
import { Avatar, presenceLabel } from "./Avatar";
import { X } from "@lucide/solid";

export function ChannelMembers(props: {
  channel: Channel;
  listening: ReadonlySet<string>;
  title: string;
  me?: string;
  people: Participant[];
  person: (id: string) => Participant | undefined;
  canManage: boolean;
  busy: boolean;
  run: RunAction;
  close: () => void;
}) {
  const [target, setTarget] = createSignal("");
  const members = createMemo(() => new Set(props.channel.members));
  const [showArchived, setShowArchived] = createSignal(false);
  const visible = createMemo(() =>
    (props.channel.members || []).filter(
      (id) => props.person(id)?.presence !== "archived",
    ),
  );
  const archivedCount = () => members().size - visible().length;
  const isAdmin = (id: string) => props.channel.admins?.includes(id);
  const candidates = createMemo(() =>
    props.people.filter(
      (p) =>
        p.role !== "integration" &&
        p.presence !== "archived" &&
        !members().has(p.id),
    ),
  );
  const ownerMissing = (p: Participant) =>
    props.channel.kind === "private" &&
    !!p.owner_id &&
    !members().has(p.owner_id);
  const canInvite = () =>
    !props.busy &&
    candidates().some((p) => p.id === target() && !ownerMissing(p));
  function invite() {
    if (canInvite())
      void props.run(
        { op: "invite", channel: props.channel.id, target: target() },
        () => setTarget(""),
      );
  }
  return (
    <>
      <h2>Members of {props.title}</h2>
      <p>Agents and their owners have separate memberships.</p>
      <Show when={archivedCount() > 0}>
        <button
          class="text-button"
          aria-expanded={showArchived() ? "true" : "false"}
          onClick={() => setShowArchived(!showArchived())}
        >
          {showArchived() ? "Hide" : "Show"} archived agents ({archivedCount()})
        </button>
      </Show>
      <For each={showArchived() ? props.channel.members : visible()}>
        {(id) => {
          const member = () => props.person(id);
          const listening = () => props.listening.has(id);
          const owner = () => member()?.owner_id;
          return (
            <div class="row member-row">
              <Avatar person={member()} listening={listening()} />
              <div class="grow">
                <strong>{member()?.name || id}</strong>
                <Show when={owner()}>
                  <span class="owner">
                    {" "}
                    · Agent for{" "}
                    {props.person(owner()!)?.name || "unknown member"}
                  </span>
                </Show>
                <p>
                  <span class="handle">@{member()?.handle}</span>
                  {isAdmin(id) && " · Channel admin"} ·{" "}
                  <Show when={listening()} fallback={presenceLabel(member())}>
                    <span
                      class="listening-label"
                      title="Listening for mentions in this channel"
                    >
                      Listening
                    </span>
                    <Show
                      when={
                        member()?.presence === "online" &&
                        (member()?.status === "busy" ||
                          member()?.status === "working")
                      }
                    >
                      {" · "}
                      {presenceLabel(member())}
                    </Show>
                  </Show>
                  <Show when={member()?.detail}>
                    <span class="activity">{member()?.detail}</span>
                  </Show>
                </p>
                <For
                  each={props.channel.label_listeners?.filter(
                    (l) => l.participant_id === id,
                  )}
                >
                  {(listener) => (
                    <div class="label-watch">
                      <span>Watching labels</span>
                      <For each={listener.label_filters}>
                        {(filter) => <code>{filter}</code>}
                      </For>
                    </div>
                  )}
                </For>
              </div>
              <Show when={props.canManage && id !== props.me}>
                <Show when={!owner()}>
                  <button
                    class="button"
                    disabled={props.busy}
                    onClick={() =>
                      props.run({
                        op: "role",
                        channel: props.channel.id,
                        target: id,
                        role: isAdmin(id) ? "member" : "admin",
                      })
                    }
                  >
                    {isAdmin(id) ? "Remove admin" : "Make admin"}
                  </button>
                </Show>
                <button
                  class="icon-button"
                  disabled={props.busy}
                  aria-label={`Remove ${member()?.name || id}`}
                  title="Remove"
                  onClick={() =>
                    props.run({
                      op: "remove",
                      channel: props.channel.id,
                      target: id,
                    })
                  }
                >
                  <X size={16} />
                </button>
              </Show>
            </div>
          );
        }}
      </For>
      <Show when={props.canManage}>
        <div class="section">
          <label class="field">
            Invite a participant
            <select
              value={target()}
              onChange={(e) => setTarget(e.currentTarget.value)}
            >
              <option value="">Choose a participant</option>
              <For each={candidates()}>
                {(p) => (
                  <option value={p.id} disabled={ownerMissing(p)}>
                    {p.name} (@{p.handle})
                    {p.owner_id
                      ? ownerMissing(p)
                        ? ` · Invite ${props.person(p.owner_id)?.name || "the owner"} first`
                        : ` · agent owned by ${props.person(p.owner_id)?.name || "unknown member"}`
                      : ""}
                  </option>
                )}
              </For>
            </select>
          </label>
          <button class="button" disabled={!canInvite()} onClick={invite}>
            Invite
          </button>
        </div>
      </Show>
      <div class="dialog-actions">
        <button class="button" onClick={props.close}>
          Close
        </button>
      </div>
    </>
  );
}
