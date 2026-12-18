import { Tag, Reply } from "@lucide/solid";
import { For, Show } from "solid-js";
import type { Message, Participant } from "./api";
import { displayTime, safeMarkdown } from "./format";
import { Avatar } from "./Avatar";
import { CopyLink } from "./CopyLink";
import { channelHash } from "./navigation";

export function Quote(props: {
  quote?: Message["quote"];
  person: (id: string) => Participant | undefined;
}) {
  return (
    <blockquote class="quote">
      <div class="quote-heading">
        <Reply size={14} aria-hidden="true" />
        <Show when={props.quote} fallback="In reply to an unavailable message">
          {(quote) => (
            <span>
              Replying to{" "}
              <strong>
                {props.person(quote().author_id)?.name || "Unknown participant"}
              </strong>
            </span>
          )}
        </Show>
      </div>
      <Show when={props.quote}>
        {(quote) => <span class="quote-text">{quote().text}</span>}
      </Show>
    </blockquote>
  );
}

export function MessageRow(props: {
  message: Message;
  active?: boolean;
  editLabels: (message: Message) => void;
  filter: (label: string) => void;
  canReply?: boolean;
  person: (id: string) => Participant | undefined;
  reply: (message: Message) => void;
  openMessage: (channel: string, message: string) => void;
  onError: (message: string) => void;
}) {
  const author = () => props.person(props.message.author_id);
  return (
    <article class={["message", { "active-message": props.active }]}>
      <Avatar person={author()} />
      <div class="message-body">
        <div class="message-head">
          <div class="byline">
            <Show
              when={author()?.handle && author()?.role !== "integration"}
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
            <Show when={author()?.role === "integration"}>
              <span class="owner"> · Integration</span>
            </Show>
            <Show when={author()?.owner_id}>
              <span class="owner">
                {" "}
                · Agent for{" "}
                {props.person(author()!.owner_id!)?.name || "a member"}
              </span>
            </Show>
          </div>
          <time datetime={props.message.created_at}>
            {displayTime(props.message.created_at)}
          </time>
        </div>
        <Show when={props.message.reply_to}>
          {(id) => (
            <Show
              when={props.message.quote}
              fallback={<Quote person={props.person} />}
            >
              <a
                class="quote-link"
                href={channelHash(props.message.channel_id, id())}
                onClick={(event) => {
                  if (
                    event.button !== 0 ||
                    event.ctrlKey ||
                    event.metaKey ||
                    event.shiftKey ||
                    event.altKey
                  )
                    return;
                  // A second click on the same quote won't fire hashchange.
                  event.preventDefault();
                  props.openMessage(props.message.channel_id, id());
                }}
              >
                <Quote person={props.person} quote={props.message.quote} />
              </a>
            </Show>
          )}
        </Show>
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
        <Show when={props.message.labels}>
          <div class="label-list">
            <For each={Object.entries(props.message.labels || {})}>
              {([key, value]) => (
                <button
                  class="label-chip"
                  title={`Filter by ${key}=${value}`}
                  onClick={() => props.filter(key + "=" + value)}
                >
                  <span>
                    <strong>{key}</strong>={value}
                  </span>
                </button>
              )}
            </For>
          </div>
        </Show>
        <div class="message-actions">
          <Show when={props.canReply}>
            <button
              class="text-button"
              onClick={() => props.reply(props.message)}
            >
              <Reply size={16} /> Reply
            </button>
          </Show>
          <button
            class="text-button message-labels"
            onClick={() => props.editLabels(props.message)}
          >
            <Tag size={16} /> Labels
          </button>
          <CopyLink
            hash={channelHash(props.message.channel_id, props.message.id)}
            label="Copy message link"
            onError={props.onError}
          />
        </div>
      </div>
    </article>
  );
}
