import {
  createEffect,
  createMemo,
  latest,
  createSignal,
  createUniqueId,
  For,
  Show,
} from "solid-js";
import { AtSign, Braces, Send, Tag, X } from "@lucide/solid";
import { Quote } from "./MessageRow";
import type { Message, Participant, Request } from "./api";
import { modifierKey } from "./format";
import "./composer.css";
import { LabelFields, labelError, type Pair } from "./Labels";
export function Composer(props: {
  participants?: Participant[];
  listening?: ReadonlySet<string>;
  replyingTo?: Message;
  person: (id: string) => Participant | undefined;
  cancelReply: () => void;
  channelId: string;
  channelName: string;
  busy: boolean;
  onError: (message: string) => void;
  send: (request: Request) => Promise<boolean>;
}) {
  const [text, setText] = createSignal("");
  const [metadata, setMetadata] = createSignal("");
  const [showMetadata, setShowMetadata] = createSignal(false);
  const [labels, setLabels] = createSignal<Pair[]>([]);
  const [sending, setSending] = createSignal(false);
  const [mention, setMention] = createSignal<{
    start: number;
    end: number;
    query: string;
  }>();
  const [highlighted, setHighlighted] = createSignal<string>();
  const listId = createUniqueId();
  let input!: HTMLTextAreaElement;
  createEffect(
    () => props.replyingTo,
    (reply) => {
      if (reply) input.focus({ preventScroll: true });
    },
  );
  const options = createMemo(() => {
    if (!mention()) return [];
    const query = mention()?.query.toLocaleLowerCase("en") || "";
    const all: {
      handle: string;
      name: string;
      listening?: boolean;
      status?: string;
    }[] = [
      { handle: "here", name: "Members online" },
      { handle: "channel", name: "All channel members" },
      ...(props.participants || [])
        .filter((p) => p.handle && p.presence !== "archived")
        .map((p) => ({
          handle: p.handle,
          name: p.name,
          listening: props.listening?.has(p.id),
          status: p.owner_id
            ? p.presence === "online"
              ? "Online"
              : "Offline"
            : undefined,
        })),
    ];
    const seen = new Set<string>();
    // Keep an exact handle ahead of other matches, even if another agent is listening.
    const rank = (p: (typeof all)[number]) =>
      p.handle.toLowerCase() === query ? 0 : p.listening ? 1 : 2;
    return all
      .filter((p) => {
        const handle = p.handle.toLowerCase();
        if (seen.has(handle)) return false;
        seen.add(handle);
        return (
          handle.includes(query) ||
          p.name.toLocaleLowerCase("en").includes(query)
        );
      })
      .sort((a, b) => rank(a) - rank(b));
  });
  // A roster update may insert or remove options while the user is typing.
  const active = createMemo(() =>
    highlighted() ? options().findIndex((p) => p.handle === highlighted()) : 0,
  );
  function updateMention(value: string, cursor: number) {
    const before = value.slice(0, cursor);
    const found = /(?:^|[^\p{L}\p{N}_@])@([A-Za-z0-9._-]*)$/u.exec(before);
    if (!found) {
      setMention(undefined);
      return;
    }
    setMention({
      start: cursor - found[1].length - 1,
      end:
        cursor +
        (value.slice(cursor).match(/^[A-Za-z0-9._-]*/)?.[0].length || 0),
      query: found[1],
    });
    setHighlighted(undefined);
  }
  function choose(handle: string) {
    const range = mention();
    if (!range) return;
    const value = text();
    const suffix = value.slice(range.end);
    const hasSpace = suffix.startsWith(" ");
    const replacement = `@${handle}${hasSpace ? "" : " "}`;
    setText(value.slice(0, range.start) + replacement + suffix);
    setMention(undefined);
    const cursor = range.start + replacement.length + (hasSpace ? 1 : 0);
    queueMicrotask(() => {
      input.focus();
      input.setSelectionRange(cursor, cursor);
    });
  }
  function insertMention() {
    const start = input.selectionStart,
      end = input.selectionEnd;
    const value = text();
    const prefix = start > 0 && !/\s/.test(value[start - 1]) ? " @" : "@";
    const next = value.slice(0, start) + prefix + value.slice(end);
    setText(next);
    const cursor = start + prefix.length;
    setMention({ start: cursor - 1, end: cursor, query: "" });
    setHighlighted(undefined);
    queueMicrotask(() => {
      input.focus();
      input.setSelectionRange(cursor, cursor);
    });
  }
  async function send(e: Event) {
    e.preventDefault();
    if (!text().trim() || latest(sending) || props.busy) return;
    const sentText = text(),
      sentMetadata = metadata();
    let data: unknown;
    if (metadata().trim()) {
      try {
        data = JSON.parse(metadata());
        if (!data || Array.isArray(data) || typeof data !== "object")
          throw new Error();
      } catch {
        props.onError("Metadata must be a valid JSON object.");
        return;
      }
    }
    const sentLabels = labels();
    const sentReply = props.replyingTo;
    const invalid = labelError(sentLabels);
    if (invalid) return props.onError(invalid);
    setSending(true);
    const ok = await props.send({
      op: "send",
      channel: props.channelId,
      text: sentText,
      reply_to: sentReply?.id,
      metadata: data,
      ...(sentLabels.length ? { labels: Object.fromEntries(sentLabels) } : {}),
    });
    if (ok) {
      if (sentReply && sentReply === props.replyingTo) props.cancelReply();
      if (text() === sentText) {
        setText("");
        setMention(undefined);
      }
      if (metadata() === sentMetadata) setMetadata("");
      if (labels() === sentLabels) setLabels([]);
    }
    setSending(false);
  }
  return (
    <form class="composer-wrap" onSubmit={send}>
      <div class="composer">
        <Show when={props.replyingTo}>
          {(message) => (
            <div class="reply-preview">
              <Quote quote={message()} person={props.person} />
              <button
                type="button"
                class="composer-tool"
                aria-label="Cancel reply"
                onClick={() => {
                  props.cancelReply();
                  input.focus();
                }}
              >
                <X size={16} />
              </button>
            </div>
          )}
        </Show>
        <div class="mention-anchor">
          <textarea
            ref={input}
            rows={1}
            aria-haspopup="listbox"
            aria-autocomplete="list"
            aria-controls={mention() && options().length ? listId : undefined}
            aria-activedescendant={
              mention() && options().length && active() >= 0
                ? `${listId}-${active()}`
                : undefined
            }
            aria-label={props.replyingTo ? "Write a reply" : "Write a message"}
            placeholder={
              props.replyingTo
                ? "Write a reply…"
                : `Write in ${props.channelName}…`
            }
            value={text()}
            onInput={(e) => {
              setText(e.currentTarget.value);
              updateMention(
                e.currentTarget.value,
                e.currentTarget.selectionStart,
              );
            }}
            onBlur={() => setMention(undefined)}
            onClick={(e) =>
              updateMention(
                e.currentTarget.value,
                e.currentTarget.selectionStart,
              )
            }
            onKeyUp={(e) => {
              if (["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key))
                updateMention(
                  e.currentTarget.value,
                  e.currentTarget.selectionStart,
                );
            }}
            onKeyDown={(e) => {
              if (e.isComposing) return;
              if (mention() && e.key === "Escape") {
                e.preventDefault();
                e.stopPropagation();
                setMention(undefined);
                return;
              }
              if (mention() && options().length && !e.ctrlKey && !e.metaKey) {
                if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                  e.preventDefault();
                  const step = e.key === "ArrowDown" ? 1 : -1;
                  const next =
                    (active() + step + options().length) % options().length;
                  setHighlighted(options()[next].handle);
                  document
                    .getElementById(`${listId}-${next}`)
                    ?.scrollIntoView?.({ block: "nearest" });
                  return;
                }
                if (e.key === "Enter" || e.key === "Tab") {
                  e.preventDefault();
                  const option = options()[active()];
                  if (option) choose(option.handle);
                  else setMention(undefined);
                  return;
                }
              }
              if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
                e.preventDefault();
                e.currentTarget.form?.requestSubmit();
              }
            }}
          />
          <Show when={mention() && options().length > 0}>
            <div
              class="mention-list"
              id={listId}
              role="listbox"
              aria-label="Mention suggestions"
            >
              <For each={options()}>
                {(option, index) => (
                  <button
                    type="button"
                    class="mention-option"
                    role="option"
                    id={`${listId}-${index()}`}
                    aria-selected={index() === active() ? "true" : "false"}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => choose(option.handle)}
                  >
                    <strong>@{option.handle}</strong>
                    <span>{option.name}</span>
                    <Show when={option.listening || option.status}>
                      <small class={{ "listening-label": option.listening }}>
                        {option.listening ? "Listening" : option.status}
                      </small>
                    </Show>
                  </button>
                )}
              </For>
            </div>
          </Show>
        </div>
        <Show when={showMetadata()}>
          <textarea
            aria-label="JSON metadata"
            placeholder={
              'Optional JSON metadata, for example {"source":"test"}'
            }
            value={metadata()}
            onInput={(e) => setMetadata(e.currentTarget.value)}
          />
        </Show>
        <Show when={labels().length > 0}>
          <LabelFields rows={labels()} change={setLabels} />
        </Show>
        <div class="composer-bar">
          <button
            type="button"
            class="composer-tool"
            aria-label="Insert a mention"
            title="Insert a mention"
            onClick={insertMention}
          >
            <AtSign size={16} />
          </button>
          <button
            type="button"
            class="composer-tool"
            aria-label={
              showMetadata() ? "Hide JSON metadata" : "Add JSON metadata"
            }
            aria-expanded={showMetadata() ? "true" : "false"}
            title={showMetadata() ? "Hide JSON metadata" : "Add JSON metadata"}
            onClick={() => setShowMetadata(!showMetadata())}
          >
            <Braces size={16} />
          </button>
          <button
            type="button"
            class="composer-tool"
            aria-label="Add message label"
            title="Add message label"
            disabled={labels().length >= 16}
            onClick={() => setLabels([...labels(), ["", ""]])}
          >
            <Tag size={16} />
          </button>
          <span class="hint">
            Markdown <kbd>{modifierKey} Enter</kbd>
          </span>
          <button
            class="button primary"
            disabled={!text().trim() || props.busy || sending()}
            aria-label="Send message"
          >
            <Send size={16} /> Send
          </button>
        </div>
      </div>
    </form>
  );
}
