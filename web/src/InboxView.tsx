import { For, Show } from "solid-js";
import { Check } from "lucide-solid";
import type { Participant, Request, Result } from "./api";
import { Avatar } from "./Avatar";
import { displayTime } from "./format";
export function InboxView(props: {
  state: Result;
  person: (id: string) => Participant | undefined;
  selectChannel: (id: string) => void;
  openThread: (channel: string, root: string) => Promise<void>;
  run: (request: Request) => Promise<boolean>;
}) {
  return (
    <>
      <div class="page">
        <div class="page-title">
          <div>
            <h2>Inbox</h2>
            <p>
              Mentions, replies and direct messages that need your attention.
            </p>
          </div>
        </div>
        <Show
          when={(props.state.notifications || []).length}
          fallback={
            <div class="empty">
              <strong>You’re all caught up</strong>New notifications appear here
              and remain until you acknowledge them.
            </div>
          }
        >
          <For each={props.state.notifications || []}>
            {(n) => (
              <div class="row">
                <Avatar person={props.person(n.message.author_id)} />
                <div class="grow">
                  <strong>
                    {props.person(n.message.author_id)?.name || "Participant"} ·{" "}
                    {n.kind}
                  </strong>
                  <p>{n.message.text}</p>
                  <small>{displayTime(n.message.created_at)}</small>
                </div>
                <button
                  class="button"
                  onClick={() => {
                    props.selectChannel(n.message.channel_id);
                    void props.openThread(
                      n.message.channel_id,
                      n.message.thread || n.message.id,
                    );
                  }}
                >
                  Open
                </button>
                <button
                  class="icon-button"
                  title="Acknowledge"
                  aria-label="Acknowledge notification"
                  onClick={() => props.run({ op: "ack", notification: n.id })}
                >
                  <Check size={17} />
                </button>
              </div>
            )}
          </For>
        </Show>
      </div>
    </>
  );
}
