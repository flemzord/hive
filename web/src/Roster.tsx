import { For, Show } from "solid-js";
import { SlidersHorizontal } from "lucide-solid";
import type { Participant } from "./api";
import { Avatar, presenceLabel } from "./Avatar";

export function Roster(props: {
  members: Participant[];
  person: (id: string) => Participant | undefined;
  manage: () => void;
}) {
  const groups = () => [
    { name: "Members", list: props.members.filter((p) => !p.owner_id) },
    { name: "Agents", list: props.members.filter((p) => p.owner_id) },
  ];
  return (
    <aside class="roster" aria-label="Channel presence">
      <div class="roster-heading">
        <strong>Participants</strong>
        <button
          class="icon-button"
          title="Manage members"
          aria-label="Manage members"
          onClick={props.manage}
        >
          <SlidersHorizontal size={15} />
        </button>
      </div>
      <For each={groups()}>
        {(g) => (
          <Show when={g.list.length}>
            <h3>
              {g.name} <span>{g.list.length}</span>
            </h3>
            <For each={g.list}>
              {(p) => (
                <div class="roster-item">
                  <Avatar person={p} />
                  <div>
                    <strong>{p.name}</strong>
                    <span class="handle">@{p.handle}</span>
                    <Show when={p.owner_id}>
                      <span class="roster-owner">
                        for {props.person(p.owner_id!)?.name}
                      </span>
                    </Show>
                    <Show
                      when={p.detail || p.presence !== "online" || p.status}
                    >
                      <div class="activity" title={presenceLabel(p)}>
                        {p.presence === "online" && p.detail
                          ? p.detail
                          : presenceLabel(p)}
                      </div>
                    </Show>
                  </div>
                </div>
              )}
            </For>
          </Show>
        )}
      </For>
    </aside>
  );
}
