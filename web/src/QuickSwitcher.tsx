import { createMemo, createSignal, For } from "solid-js";
import { Hash, Lock, MessageCircle } from "lucide-solid";
import type { Channel } from "./api";

export function QuickSwitcher(props: {
  channels: Channel[];
  label: (channel: Channel) => string;
  select: (id: string) => void;
  close: () => void;
}) {
  const [query, setQuery] = createSignal("");
  const [cursor, setCursor] = createSignal(0);
  const matches = createMemo(() => {
    const filter = query().trim().replace(/^[#@]/, "").toLocaleLowerCase("en");
    return props.channels.filter((c) =>
      props.label(c).toLocaleLowerCase("en").includes(filter),
    );
  });
  const open = (c: Channel) => {
    props.select(c.id);
    props.close();
  };
  function navigate(e: KeyboardEvent) {
    const count = matches().length;
    if (!count || e.isComposing) return;
    if (e.key === "Enter") {
      e.preventDefault();
      open(matches()[cursor() % count]);
    } else if (e.key === "ArrowUp" || e.key === "ArrowDown") {
      e.preventDefault();
      setCursor((cursor() + (e.key === "ArrowUp" ? -1 : 1) + count) % count);
      document
        .getElementById("quick-" + cursor())
        ?.scrollIntoView?.({ block: "nearest" });
    }
  }
  return (
    <>
      <h2>Quick switcher</h2>
      <p>Search channels, archives, or direct messages.</p>
      <label class="field">
        Conversation
        <input
          autofocus
          value={query()}
          onInput={(e) => {
            setQuery(e.currentTarget.value);
            setCursor(0);
          }}
          onKeyDown={navigate}
          placeholder="Channel or participant name"
        />
      </label>
      <div class="quick-results">
        <For each={matches()} fallback={<p>No conversations found.</p>}>
          {(c, index) => (
            <button
              id={"quick-" + index()}
              class="quick-result"
              classList={{ highlight: cursor() === index() }}
              onClick={() => open(c)}
            >
              {c.kind === "private" ? (
                <Lock size={16} />
              ) : c.kind === "dm" ? (
                <MessageCircle size={16} />
              ) : (
                <Hash size={16} />
              )}
              {props.label(c)}
              {c.archived ? " · Archived" : ""}
            </button>
          )}
        </For>
      </div>
      <div class="dialog-actions">
        <button class="button" onClick={props.close}>
          Close
        </button>
      </div>
    </>
  );
}
