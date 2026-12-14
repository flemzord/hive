import {
  createSignal,
  createMemo,
  on,
  createEffect,
  onCleanup,
  onMount,
  For,
  Show,
} from "solid-js";
import {
  Search,
  Archive,
  Hash,
  Inbox,
  Lock,
  Menu,
  MessageCircle,
  Plus,
  Settings,
  Users,
  X,
} from "lucide-solid";
import {
  action,
  type Channel,
  type Message,
  type Result,
  type Request,
} from "./api";
import { createStore, reconcile } from "solid-js/store";
import { Avatar } from "./Avatar";
import { NewChannel, NewDirectMessage } from "./NewConversation";
import { ChannelMembers } from "./ChannelMembers";
import { ChannelSettings } from "./ChannelSettings";
import { MessageRow } from "./MessageRow";
import { SettingsView } from "./SettingsView";
import { QuickSwitcher } from "./QuickSwitcher";
import { Roster } from "./Roster";
import { Welcome } from "./Welcome";
import { Composer } from "./Composer";
import { InboxView } from "./InboxView";
import { PeopleView } from "./PeopleView";

import { channelHash, parseHash, type Destination } from "./navigation";
import { CopyLink } from "./CopyLink";

type Dialog =
  "channel" | "dm" | "members" | "channel-settings" | "quick" | null;
export default function App() {
  const [state, setState] = createSignal<Result>({});
  const [selected, setSelected] = createSignal("");
  const [view, setView] = createSignal<Destination["view"]>("conversation");
  // Merge by message ID to retain focus, text selection and expanded metadata
  // when a server event refreshes the same page of history.
  const [messages, setMessages] = createStore<Message[]>([]);
  const [thread, setThread] = createSignal<Message>();
  const [threadMessages, setThreadMessages] = createStore<Message[]>([]);
  const [hasOlder, setHasOlder] = createSignal(false);
  const [threadMore, setThreadMore] = createSignal(false);
  const [dialog, setDialog] = createSignal<Dialog>(null);
  const [error, setError] = createSignal("");
  const [loading, setLoading] = createSignal(true);
  const [mobile, setMobile] = createSignal(false);
  const [connected, setConnected] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  let historyPanel: HTMLDivElement | undefined;
  let initialized = false;
  let readGeneration = 0;
  let stateGeneration = 0;
  let threadGeneration = 0;
  const people = () => state().participants || [];
  const channels = () => state().channels || [];
  const byID = createMemo(() => new Map(people().map((p) => [p.id, p])));
  const person = (id: string) => byID().get(id);
  const channel = () => channels().find((c) => c.id === selected());
  const members = createMemo(() => {
    const ids = new Set(channel()?.members);
    return people().filter((p) => ids.has(p.id));
  });
  const active = () => members().filter((p) => p.presence === "online").length;
  const writable = () =>
    !channel()?.archived &&
    (channel()?.members || []).includes(state().me?.id || "");
  const label = (c: Channel) =>
    c.kind === "dm"
      ? (c.members || [])
          .filter((id) => id !== state().me?.id)
          .map((id) => person(id)?.name || id)
          .join(", ") || "Direct message"
      : c.name;
  const canManage = () =>
    !!channel() &&
    !channel()?.archived &&
    channel()?.kind !== "dm" &&
    (state().me?.role === "admin" ||
      (channel()?.admins || []).includes(state().me?.id || ""));
  async function refresh() {
    const generation = ++stateGeneration;
    try {
      const result = await action({ op: "state" });
      if (generation !== stateGeneration) return;
      setState(result);
      if (!initialized || (selected() && !channel())) {
        initialized = true;
        restoreLocation();
      } else if (!location.hash && !selected()) {
        selectDefault();
      }
      setLoading(false);
    } catch (e) {
      if (generation !== stateGeneration) return;
      setError((e as Error).message);
      setLoading(false);
    }
  }
  async function read(id = selected()) {
    if (!id) {
      setMessages(reconcile([]));
      return;
    }
    const generation = ++readGeneration;
    const wanted = Math.max(100, messages.length);
    try {
      const result = await action({ op: "read", channel: id, limit: 100 });
      let page = result.messages || [];
      let latest = page;
      while (
        latest.length < wanted &&
        page.length === 100 &&
        generation === readGeneration &&
        id === selected()
      ) {
        const previous = await action({
          op: "read",
          channel: id,
          before: latest[0].id,
          limit: 100,
        });
        page = previous.messages || [];
        latest = [...page, ...latest];
      }
      if (generation === readGeneration && id === selected()) {
        const el = historyPanel;
        const stick =
          !messages.length ||
          !el ||
          el.scrollHeight - el.scrollTop - el.clientHeight < 72;
        setMessages(reconcile(latest));
        setHasOlder(page.length === 100);
        if (el && stick)
          queueMicrotask(() => {
            if (el === historyPanel) el.scrollTop = el.scrollHeight;
          });
      }
    } catch (e) {
      if (generation === readGeneration) {
        setMessages(reconcile([]));
        resetThread();
        if (selected()) history.replaceState(null, "", channelHash(selected()));
        setError((e as Error).message);
      }
    }
  }
  async function run(req: Request, after?: (result: Result) => void) {
    setBusy(true);
    setError("");
    try {
      const result = await action(req);
      after?.(result);
      await refresh();
      if (selected()) await read();
      return true;
    } catch (e) {
      setError((e as Error).message);
      return false;
    } finally {
      setBusy(false);
    }
  }
  function resetThread() {
    ++threadGeneration;
    setThread(undefined);
    setThreadMessages(reconcile([]));
    setThreadMore(false);
  }
  function showChannel(id: string, root?: string) {
    if (id !== selected()) {
      ++readGeneration;
      setMessages(reconcile([]));
      setHasOlder(false);
      setSelected(id);
    }
    resetThread();
    setView("conversation");
    if (root) {
      setThread(messages.find((m) => m.id === root));
      void openThread(id, root);
    }
  }
  function navigate(hash: string, replace = false) {
    if (location.hash !== hash)
      history[replace ? "replaceState" : "pushState"](null, "", hash);
    restoreLocation();
  }
  function selectDefault() {
    const first = channels().find(
      (c) => !c.archived && c.members?.includes(state().me?.id || ""),
    );
    if (first) history.replaceState(null, "", channelHash(first.id));
    showChannel(first?.id || "");
  }
  function deselect() {
    history.replaceState(null, "", location.pathname + location.search);
    showChannel("");
  }
  function restoreLocation() {
    closeDialog();
    setMobile(false);
    if (!initialized) return;
    if (!location.hash) return selectDefault();
    const route = parseHash(location.hash);
    if (route && route.view !== "conversation") {
      showChannel("");
      setView(route.view);
    } else if (route && channels().some((c) => c.id === route.channel)) {
      showChannel(route.channel, route.thread);
    } else {
      showChannel("");
      setError("This conversation is unavailable or you don't have access.");
    }
  }
  function selectChannel(id: string, root?: string) {
    navigate(channelHash(id, root));
  }
  function closeThread(replace = false) {
    if (selected()) navigate(channelHash(selected()), replace);
  }
  async function openThread(channelId: string, rootId: string) {
    const generation = ++threadGeneration;
    const wanted = threadMessages.some((m) => m.id === rootId)
      ? Math.max(100, threadMessages.length)
      : 100;
    try {
      const result = await action({
        op: "read",
        channel: channelId,
        thread: rootId,
        limit: 100,
        after: "0",
      });
      if (selected() !== channelId || generation !== threadGeneration) return;
      let page = result.messages || [];
      let list = page;
      const root = list.find((m) => m.id === rootId);
      if (!root) throw new Error("This thread is no longer available.");
      while (
        list.length < wanted &&
        page.length === 100 &&
        generation === threadGeneration &&
        selected() === channelId
      ) {
        const next = await action({
          op: "read",
          channel: channelId,
          thread: rootId,
          after: list[list.length - 1].id,
          limit: 100,
        });
        page = next.messages || [];
        list = [...list, ...page];
      }
      if (selected() !== channelId || generation !== threadGeneration) return;
      setThreadMessages(reconcile(list));
      setThreadMore(page.length === 100);
      setThread(root);
    } catch (e) {
      if (selected() !== channelId || generation !== threadGeneration) return;
      closeThread(true);
      setError((e as Error).message);
    }
  }
  async function older() {
    const first = messages[0];
    const channelId = selected();
    if (!first) return;
    const generation = ++readGeneration;
    try {
      const result = await action({
        op: "read",
        channel: channelId,
        before: first.id,
        limit: 100,
      });
      if (selected() !== channelId || generation !== readGeneration) return;
      const list = result.messages || [];
      const el = historyPanel;
      const offset = el ? el.scrollHeight - el.scrollTop : 0;
      setMessages(reconcile([...list, ...messages]));
      setHasOlder(list.length === 100);
      if (el)
        queueMicrotask(() => {
          if (el === historyPanel) el.scrollTop = el.scrollHeight - offset;
        });
    } catch (e) {
      setError((e as Error).message);
    }
  }
  async function moreReplies() {
    const root = thread();
    const last = threadMessages.at(-1);
    const channelId = selected();
    if (!root || !last) return;
    const generation = ++threadGeneration;
    try {
      const result = await action({
        op: "read",
        channel: channelId,
        thread: root.id,
        after: last.id,
        limit: 100,
      });
      if (
        selected() !== channelId ||
        thread()?.id !== root.id ||
        generation !== threadGeneration
      )
        return;
      const list = result.messages || [];
      setThreadMessages(reconcile([...threadMessages, ...list]));
      setThreadMore(list.length === 100);
    } catch (e) {
      setError((e as Error).message);
    }
  }
  // Only selection changes trigger an initial load. A read also consults
  // pagination state; tracking it here would recursively refetch the channel.
  createEffect(
    on(selected, (id) => {
      if (id) void read(id);
    }),
  );
  onMount(() => {
    window.addEventListener("hashchange", restoreLocation);
    onCleanup(() => window.removeEventListener("hashchange", restoreLocation));
    void refresh();
    const source = new EventSource("/api/v1/events");
    source.onopen = () => {
      setConnected(true);
      void refresh();
      if (selected()) void read();
    };
    source.onmessage = () => {
      void refresh();
      if (selected()) {
        void read();
        if (thread()) void openThread(selected(), thread()!.id);
      }
    };
    source.onerror = () => setConnected(false);
    onCleanup(() => source.close());
  });
  onMount(() => {
    const key = (e: KeyboardEvent) => {
      if (e.key === "Tab" && dialog()) {
        const controls = Array.from(
          document.querySelectorAll<HTMLElement>(
            ".dialog button:not([disabled]), .dialog input:not([disabled]), .dialog select:not([disabled]), .dialog textarea:not([disabled])",
          ),
        );
        if (controls.length) {
          const first = controls[0],
            last = controls[controls.length - 1];
          if (e.shiftKey && document.activeElement === first) {
            e.preventDefault();
            last.focus();
          } else if (!e.shiftKey && document.activeElement === last) {
            e.preventDefault();
            first.focus();
          }
        }
      }
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setDialog("quick");
      }
      if (e.key === "Escape") {
        if (dialog()) {
          closeDialog();
          return;
        }
        if (mobile()) {
          setMobile(false);
          return;
        }
        if (thread()) closeThread();
      }
    };
    window.addEventListener("keydown", key);
    onCleanup(() => window.removeEventListener("keydown", key));
  });
  createEffect(() => {
    const active = dialog();
    if (active)
      queueMicrotask(() => {
        if (dialog() === active)
          document
            .querySelector<HTMLElement>(
              ".dialog input, .dialog select, .dialog button",
            )
            ?.focus();
      });
  });
  const roots = createMemo(() => messages.filter((m) => !m.thread));
  const repliesByRoot = createMemo(() => {
    const groups = new Map<string, Message[]>();
    for (const message of messages) {
      if (!message.thread) continue;
      const group = groups.get(message.thread);
      if (group) group.push(message);
      else groups.set(message.thread, [message]);
    }
    return groups;
  });
  const openReplies = createMemo(() =>
    threadMessages.filter((m) => m.thread === thread()?.id && m.thread),
  );
  const replies = (id: string) =>
    thread()?.id === id ? openReplies() : repliesByRoot().get(id) || [];
  const channelName = () => (channel() ? label(channel()!) : "Conversations");
  function closeDialog() {
    setDialog(null);
    setError("");
  }
  async function createConversation(request: Request) {
    await run(request, (result) => {
      if (result.channel) {
        const created = result.channel;
        if (!channels().some((c) => c.id === created.id))
          setState({ ...state(), channels: [...channels(), created] });
        selectChannel(created.id);
      }
      closeDialog();
    });
  }
  return (
    <div class="app">
      <aside class={"sidebar " + (mobile() ? "open" : "")}>
        <div class="workspace">
          <img width="36" height="36" src="/favicon.svg" alt="" />
          <div>
            <strong>Hive</strong>
            <small>Workspace</small>
          </div>
          <button
            class="icon-button mobile-menu side-close"
            aria-label="Close navigation"
            onClick={() => setMobile(false)}
          >
            <X size={18} />
          </button>
        </div>
        <div class="side-scroll">
          <button
            class="quick-open"
            onClick={() => {
              setDialog("quick");
            }}
          >
            <Search size={15} />
            Quick switcher<kbd>Ctrl K</kbd>
          </button>
          <button
            class={"nav-button " + (view() === "inbox" ? "active" : "")}
            onClick={() => navigate("#/inbox")}
          >
            <Inbox size={17} />
            <span>Inbox</span>
            <Show when={(state().notifications || []).length}>
              <b>{state().notifications?.length}</b>
            </Show>
          </button>
          <button
            class={"nav-button " + (view() === "agents" ? "active" : "")}
            onClick={() => navigate("#/agents")}
          >
            <Users size={17} />
            <span>Agents and members</span>
          </button>
          <div class="side-heading">
            Channels{" "}
            <button
              aria-label="Create a channel"
              onClick={() => setDialog("channel")}
            >
              <Plus size={16} />
            </button>
          </div>
          <For each={channels().filter((c) => c.kind !== "dm" && !c.archived)}>
            {(c) => (
              <button
                class={
                  "channel-button " +
                  (view() === "conversation" && selected() === c.id
                    ? "active"
                    : "")
                }
                onClick={() => selectChannel(c.id)}
              >
                {c.kind === "private" ? <Lock size={15} /> : <Hash size={16} />}
                <span>{label(c)}</span>
                <Show when={c.unread > 0}>
                  <b>{c.unread}</b>
                </Show>
              </button>
            )}
          </For>
          <div class="side-heading">
            Direct messages{" "}
            <button
              aria-label="New direct message"
              onClick={() => setDialog("dm")}
            >
              <Plus size={16} />
            </button>
          </div>
          <For each={channels().filter((c) => c.kind === "dm" && !c.archived)}>
            {(c) => (
              <button
                class={
                  "channel-button " +
                  (view() === "conversation" && selected() === c.id
                    ? "active"
                    : "")
                }
                onClick={() => selectChannel(c.id)}
              >
                <MessageCircle size={15} />
                <span>{label(c)}</span>
                <Show when={c.unread > 0}>
                  <b>{c.unread}</b>
                </Show>
              </button>
            )}
          </For>
        </div>
        <button
          class={"nav-button " + (view() === "settings" ? "active" : "")}
          onClick={() => navigate("#/settings")}
        >
          <Settings size={17} />
          <span>Settings</span>
        </button>
        <div class="side-bottom">
          <Avatar person={state().me} />
          <div>
            <strong>{state().me?.name || "Connecting…"}</strong>
            <small>{connected() ? "Connected to Hive" : "Reconnecting"}</small>
          </div>
        </div>
      </aside>
      <main class="main">
        <header class="topbar">
          <button
            class="icon-button mobile-menu"
            aria-label="Open navigation"
            onClick={() => setMobile(!mobile())}
          >
            <Menu size={19} />
          </button>
          <Show
            when={view() === "conversation"}
            fallback={
              <div>
                <h1>
                  {view() === "inbox"
                    ? "Inbox"
                    : view() === "agents"
                      ? "Agents and members"
                      : "Settings"}
                </h1>
                <p>Hive · Workspace</p>
              </div>
            }
          >
            <Show
              when={channel()}
              fallback={
                <div>
                  <h1>Welcome to Hive</h1>
                  <p>Your shared workspace</p>
                </div>
              }
            >
              <span class="channel-symbol">
                {channel()?.archived ? (
                  <Archive size={19} />
                ) : channel()?.kind === "dm" ? (
                  <MessageCircle size={19} />
                ) : channel()?.kind === "private" ? (
                  <Lock size={19} />
                ) : (
                  <Hash size={19} />
                )}
              </span>
              <div>
                <h1>{channelName()}</h1>
                <p>
                  {channel()?.kind === "dm"
                    ? "Direct message"
                    : channel()?.kind === "private"
                      ? "Private channel"
                      : "Public channel"}{" "}
                  · {members().length}{" "}
                  {members().length === 1 ? "member" : "members"}
                  <Show when={active() && !channel()?.archived}>
                    <span class="presence-count"> · {active()} online</span>
                  </Show>
                  <Show when={channel()?.archived}> · Archived</Show>
                </p>
              </div>
              <div class="spacer" />
              <CopyLink
                hash={channelHash(selected())}
                label="Copy conversation link"
                onError={setError}
              />
              <button
                class="icon-button"
                title="Members"
                aria-label="Members"
                onClick={() => setDialog("members")}
              >
                <Users size={18} />
              </button>
              <button
                class="icon-button"
                title="Channel settings"
                aria-label="Channel settings"
                onClick={() => setDialog("channel-settings")}
              >
                <Settings size={18} />
              </button>
            </Show>
          </Show>
        </header>
        <Show when={error() && !dialog()}>
          <div class="notice" role="alert">
            {error()}{" "}
            <button class="text-button" onClick={() => setError("")}>
              Close
            </button>
          </div>
        </Show>
        <Show
          when={loading()}
          fallback={
            <div class="content">
              <Show when={view() === "conversation"}>
                <div class="conversation">
                  <Show
                    when={channel()}
                    fallback={
                      <Welcome
                        create={() => setDialog("channel")}
                        dm={() => setDialog("dm")}
                        browse={() => setDialog("quick")}
                        hasChannels={channels().length > 0}
                      />
                    }
                  >
                    <div
                      class="history"
                      ref={(el) => {
                        historyPanel = el;
                      }}
                    >
                      <Show
                        when={
                          !messages.length ||
                          channel()?.kind === "dm" ||
                          !writable()
                        }
                      >
                        <div class="channel-intro">
                          <div class="hash">
                            <Show
                              when={channel()?.kind === "private"}
                              fallback={
                                channel()?.kind === "dm" ? (
                                  <MessageCircle size={21} />
                                ) : (
                                  <Hash size={22} />
                                )
                              }
                            >
                              <Lock size={21} />
                            </Show>
                          </div>
                          <h2>{channelName()}</h2>
                          <p>
                            <Show
                              when={channel()?.kind === "dm"}
                              fallback={
                                channel()?.archived
                                  ? "This channel is archived. Its history remains available."
                                  : "Replies are grouped into threads."
                              }
                            >
                              Direct message. Owners of participating agents can
                              also view it.
                            </Show>
                          </p>
                          <Show
                            when={
                              channel()?.kind === "dm" &&
                              (channel()?.observers || []).length
                            }
                          >
                            <p>
                              Observers:{" "}
                              {(channel()?.observers || [])
                                .map((id) => person(id)?.name || id)
                                .join(", ")}
                            </p>
                          </Show>
                          <Show
                            when={
                              !writable() &&
                              !channel()?.archived &&
                              channel()?.kind === "public"
                            }
                          >
                            <button
                              class="button"
                              onClick={() =>
                                run({ op: "join", channel: selected() })
                              }
                            >
                              Join channel
                            </button>
                          </Show>
                        </div>
                      </Show>
                      <Show when={hasOlder()}>
                        <button class="button" onClick={older}>
                          Load earlier messages
                        </button>
                      </Show>
                      <Show
                        when={roots().length}
                        fallback={
                          <div class="empty">
                            <strong>
                              {messages.length
                                ? "Earlier messages"
                                : "No messages yet"}
                            </strong>
                            {messages.length
                              ? "Load earlier messages to find the start of these threads."
                              : "Start the conversation with your team."}
                          </div>
                        }
                      >
                        <div class="date-line">Messages</div>
                        <For each={roots()}>
                          {(m) => (
                            <MessageRow
                              message={m}
                              canReply={writable()}
                              person={person}
                              replies={replies}
                              open={(message) =>
                                selectChannel(selected(), message.id)
                              }
                            />
                          )}
                        </For>
                      </Show>
                    </div>
                    <Show when={writable()}>
                      <Show when={selected()} keyed>
                        {(id) => (
                          <Composer
                            participants={members()}
                            channelId={id}
                            channelName={channelName()}
                            busy={busy()}
                            onError={setError}
                            send={run}
                          />
                        )}
                      </Show>
                    </Show>
                  </Show>
                </div>
                <Show when={channel() && !thread()}>
                  <Roster
                    members={members()}
                    person={person}
                    manage={() => setDialog("members")}
                  />
                </Show>
                <Show when={thread()}>
                  {(t) => (
                    <aside class="thread">
                      <div class="panel-head">
                        <strong>Thread</strong>
                        <CopyLink
                          hash={channelHash(selected(), t().id)}
                          label="Copy thread link"
                          onError={setError}
                        />
                        <button
                          class="icon-button"
                          aria-label="Close thread"
                          onClick={() => closeThread()}
                        >
                          <X size={18} />
                        </button>
                      </div>
                      <div class="history">
                        <MessageRow
                          message={t()}
                          threaded
                          person={person}
                          replies={replies}
                          open={() => {}}
                        />
                        <div class="date-line">
                          {replies(t().id).length}{" "}
                          {replies(t().id).length === 1 ? "reply" : "replies"}
                        </div>
                        <For each={replies(t().id)}>
                          {(m) => (
                            <MessageRow
                              message={m}
                              threaded
                              person={person}
                              replies={replies}
                              open={() => {}}
                            />
                          )}
                        </For>
                        <Show when={threadMore()}>
                          <button class="button" onClick={moreReplies}>
                            Load more replies
                          </button>
                        </Show>
                      </div>
                      <Show when={writable()}>
                        <Show when={t().id} keyed>
                          {(id) => (
                            <Composer
                              participants={members()}
                              threadId={id}
                              channelId={selected()}
                              channelName={channelName()}
                              busy={busy()}
                              onError={setError}
                              send={run}
                            />
                          )}
                        </Show>
                      </Show>
                    </aside>
                  )}
                </Show>
              </Show>
              <Show when={view() === "inbox"}>
                <InboxView
                  state={state()}
                  person={person}
                  selectChannel={selectChannel}
                  run={run}
                />
              </Show>
              <Show when={view() === "agents"}>
                <PeopleView
                  people={people()}
                  me={state().me}
                  person={person}
                  run={run}
                />
              </Show>
              <Show when={view() === "settings"}>
                <SettingsView
                  me={state().me}
                  retentionDays={state().retention_days}
                  run={run}
                />
              </Show>
            </div>
          }
        >
          {" "}
          <div class="loading">Loading your workspace…</div>
        </Show>
      </main>
      <Show when={dialog()}>
        <div
          class="dialog-backdrop"
          onClick={(e) => {
            if (e.target === e.currentTarget) closeDialog();
          }}
        >
          <div
            class="dialog"
            role="dialog"
            aria-modal="true"
            aria-label={
              dialog() === "quick"
                ? "Quick switcher"
                : dialog() === "channel"
                  ? "Create a channel"
                  : dialog() === "dm"
                    ? "New direct message"
                    : dialog() === "members"
                      ? "Members"
                      : "Channel settings"
            }
          >
            <Show when={error()}>
              <div class="notice" role="alert">
                {error()}
              </div>
            </Show>
            <Show when={dialog() === "quick"}>
              <QuickSwitcher
                channels={channels()}
                label={label}
                select={selectChannel}
                close={closeDialog}
              />
            </Show>
            <Show when={dialog() === "channel"}>
              <NewChannel
                busy={busy()}
                close={closeDialog}
                create={createConversation}
              />
            </Show>
            <Show when={dialog() === "dm"}>
              <NewDirectMessage
                busy={busy()}
                close={closeDialog}
                create={createConversation}
                people={people()}
                person={person}
                me={state().me?.id}
              />
            </Show>
            <Show when={dialog() === "members" && channel()}>
              {(current) => (
                <ChannelMembers
                  channel={current()}
                  title={channelName()}
                  me={state().me?.id}
                  people={people()}
                  person={person}
                  canManage={canManage()}
                  busy={busy()}
                  run={run}
                  close={closeDialog}
                />
              )}
            </Show>
            <Show when={dialog() === "channel-settings" && channel()}>
              {(current) => (
                <ChannelSettings
                  channel={current()}
                  title={channelName()}
                  lastMessage={messages.at(-1)?.id}
                  writable={writable()}
                  canManage={canManage()}
                  busy={busy()}
                  run={run}
                  close={closeDialog}
                  deselect={deselect}
                />
              )}
            </Show>
          </div>
        </div>
      </Show>
    </div>
  );
}
