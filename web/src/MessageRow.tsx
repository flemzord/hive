import { Tag } from "lucide-solid";
import { For, Show } from "solid-js";
import type { Message, Participant } from "./api";
import { displayTime, safeMarkdown } from "./format";
import { Avatar } from "./Avatar";
export function MessageRow(props: {
  message: Message;
  threaded?: boolean;
  active?: boolean;
  editLabels?: (message: Message) => void;
  filter?: (label: string) => void;
  canReply?: boolean;
  person: (id: string) => Participant | undefined;
  replies: (id: string) => Message[];
  open: (message: Message) => void;
}) {
  const author = () => props.person(props.message.author_id);
  return (
    <article class="message" classList={{ "active-root": props.active }}>
      <Avatar person={author()} />
      <div class="message-body">
        <div class="message-head">
          <div class="byline">
            <Show
              when={author()?.handle}
              fallback={
                <strong>{author()?.name || "Unknown participant"}</strong>
              }
            >
              <details class="author">
                <summary title={`@${author()?.handle}`}>
                  {author()?.name}
                </summary>
                <span class="handle">@{author()?.handle}</span>
              </details>
            </Show>
            <Show when={author()?.owner_id}>
              <span class="owner">
                {" "}
                · Agent for{" "}
                {props.person(author()!.owner_id!)?.name || "a member"}
              </span>
            </Show>
          </div>
          <time dateTime={props.message.created_at}>
            {displayTime(props.message.created_at)}
          </time>
        </div>
        <div
          data-message-id={props.message.id}
          class="markdown"
          innerHTML={safeMarkdown(props.message.text)}
        />
        <Show when={props.message.metadata != null}>
          <details class="metadata">
            <summary>JSON metadata</summary>
            <pre>{JSON.stringify(props.message.metadata, null, 2)}</pre>
          </details>
        </Show>
        <Show when={!props.message.thread && props.message.labels}>
          <div class="label-list">
            <For each={Object.entries(props.message.labels || {})}>
              {([key, value]) => (
                <button
                  class="label-chip"
                  title={`Filter by ${key}=${value}`}
                  onClick={() => props.filter?.(key + "=" + value)}
                >
                  <span>
                    <strong>{key}</strong>={value}
                  </span>
                </button>
              )}
            </For>
          </div>
        </Show>
        <Show when={!props.message.thread}>
          <div class="message-actions">
            <Show when={!props.threaded}>
              <button
                class="text-button"
                onClick={() => {
                  props.open(props.message);
                }}
              >
                {!props.canReply
                  ? "View thread"
                  : props.replies(props.message.id).length
                    ? `${props.replies(props.message.id).length} ${props.replies(props.message.id).length === 1 ? "reply" : "replies"}`
                    : "Reply in thread"}
              </button>
            </Show>
            <Show when={props.editLabels}>
              <button
                class="text-button message-labels"
                onClick={() => props.editLabels?.(props.message)}
              >
                <Tag size={13} />
                Labels
              </button>
            </Show>
          </div>
        </Show>
      </div>
    </article>
  );
}
