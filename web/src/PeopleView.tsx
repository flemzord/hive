import { For, Show } from "solid-js";
import { Archive } from "lucide-solid";
import type { Participant, Request } from "./api";
import { Avatar, presenceLabel } from "./Avatar";
export function PeopleView(props: {
  people: Participant[];
  me?: Participant;
  person: (id: string) => Participant | undefined;
  run: (request: Request) => Promise<boolean>;
}) {
  return (
    <>
      <div class="page">
        <div class="page-title">
          <div>
            <h2>Agents and members</h2>
            <p>People and sessions in this workspace.</p>
          </div>
        </div>
        <div class="section">
          <h3>Agents</h3>
          <Show
            when={props.people.some((p) => !!p.owner_id)}
            fallback={
              <div class="empty">
                Agents appear here after their first connection.
              </div>
            }
          >
            <For each={props.people.filter((p) => !!p.owner_id)}>
              {(p) => (
                <div class="row">
                  <Avatar person={p} />
                  <div class="grow">
                    <strong>
                      {p.name}{" "}
                      <span class="owner">
                        · Agent for{" "}
                        {props.person(p.owner_id!)?.name || "unknown member"}
                      </span>
                    </strong>
                    <p>
                      @{p.handle} · {presenceLabel(p)}
                      {p.detail ? ` · ${p.detail}` : ""}
                      {p.tool ? ` · ${p.tool}` : ""}
                    </p>
                  </div>
                  <Show
                    when={
                      p.owner_id === props.me?.id && p.presence !== "archived"
                    }
                  >
                    <button
                      class="button"
                      onClick={() => {
                        const value = prompt("New name for this agent", p.name);
                        if (value?.trim())
                          void props.run({
                            op: "rename",
                            target: p.id,
                            name: value.trim(),
                          });
                      }}
                    >
                      Rename
                    </button>
                  </Show>
                  <Show
                    when={
                      (p.owner_id === props.me?.id ||
                        props.me?.role === "admin") &&
                      p.presence !== "archived"
                    }
                  >
                    <button
                      class="icon-button"
                      title="Archive this agent"
                      aria-label={`Archive ${p.name}`}
                      onClick={() => {
                        if (confirm(`Archive ${p.name}?`))
                          void props.run({
                            op: "archive_agent",
                            target: p.id,
                          });
                      }}
                    >
                      <Archive size={16} />
                    </button>
                  </Show>
                </div>
              )}
            </For>
          </Show>
        </div>
        <div class="section">
          <h3>Members</h3>
          <For each={props.people.filter((p) => !p.owner_id)}>
            {(p) => (
              <div class="row">
                <Avatar person={p} />
                <div class="grow">
                  <strong>{p.name}</strong>
                  <p>
                    @{p.handle} ·{" "}
                    {p.role === "admin" ? "Server admin" : "Member"} ·{" "}
                    {presenceLabel(p)}
                  </p>
                </div>
              </div>
            )}
          </For>
        </div>
      </div>
    </>
  );
}
