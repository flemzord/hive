import { Show } from "solid-js";
import type { Message, Participant } from "./api";
import { displayTime, safeMarkdown } from "./format";
import { Avatar } from "./Avatar";
export function MessageRow(props: {
  message: Message;
  threaded?: boolean;
  canReply?: boolean;
  person: (id: string) => Participant | undefined;
  replies: (id: string) => Message[];
  open: (message: Message) => void;
}) {
  const author = () => props.person(props.message.author_id);
  return (
    <article class="message">
      <Avatar person={author()} />
      <div class="message-body">
        <div class="message-head">
          <strong>{author()?.name || "Unknown participant"}</strong>
          <Show when={author()?.owner_id}>
            <span class="badge">AGENT</span>
            <span class="owner">
              for {props.person(author()!.owner_id!)?.name || "a member"}
            </span>
          </Show>
          <Show when={author()?.handle}>
            <span class="handle">@{author()?.handle}</span>
          </Show>
          <time dateTime={props.message.created_at}>
            {displayTime(props.message.created_at)}
          </time>
        </div>
        <div class="markdown" innerHTML={safeMarkdown(props.message.text)} />
        <Show when={props.message.metadata != null}>
          <details class="metadata">
            <summary>JSON metadata</summary>
            <pre>{JSON.stringify(props.message.metadata, null, 2)}</pre>
          </details>
        </Show>
        <Show when={!props.threaded}>
          <div class="message-actions">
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
          </div>
        </Show>
      </div>
    </article>
  );
}
