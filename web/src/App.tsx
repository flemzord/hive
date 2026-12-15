import {
  batch,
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
  ArrowLeft,
  Search,
  Archive,
  ListFilter,
  Hash,
  Inbox,
  Lock,
  Menu,
  Plus,
  Settings,
  Users,
  X,
} from "lucide-solid";
import { action, type Message, type Result, type Request } from "./api";
import { createStore, reconcile } from "solid-js/store";
import { createTheme, ThemeShortcut } from "./Theme";
import { Avatar } from "./Avatar";
import { NewChannel } from "./NewChannel";
import { ChannelMembers } from "./ChannelMembers";
import { ChannelSettings } from "./ChannelSettings";
import { MessageRow } from "./MessageRow";
import { SettingsView } from "./SettingsView";
import { QuickSwitcher } from "./QuickSwitcher";
import { Welcome } from "./Welcome";
import { modifierKey } from "./format";
import { LabelDialog } from "./Labels";
import { Composer } from "./Composer";
import { createReadSync } from "./readSync";
import { InboxView } from "./InboxView";
import { PeopleView } from "./PeopleView";

import { channelHash, parseHash, type Destination } from "./navigation";
import { CopyLink } from "./CopyLink";

type Dialog =
  | "labels"
  | "filters"
  | "channel"
  | "members"
  | "channel-settings"
  | "quick"
  | null;
export default function App() {
  const theme = createTheme();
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
  const [filters, setFilters] = createSignal<string[]>([]);
  const [labelTarget, setLabelTarget] = createSignal<Message>();
  const channelFilters = () => (filters().length ? filters() : undefined);
  const [dialog, setDialog] = createSignal<Dialog>(null);
  const [error, setError] = createSignal("");
  const [loading, setLoading] = createSignal(true);
  const [mobile, setMobile] = createSignal(false);
  const [connected, setConnected] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  let threadPanel: HTMLDivElement | undefined;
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
    return people().filter((p) => ids.has(p.id) && p.presence !== "archived");
  });
  const listening = createMemo(() => new Set(channel()?.listening));
  const active = () => members().filter((p) => p.presence === "online").length;
  const writable = () =>
    !channel()?.archived &&
    (channel()?.members || []).includes(state().me?.id || "");
  const canManage = () =>
    !!channel() &&
    !channel()?.archived &&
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
      const result = await action({
        op: "read",
        channel: id,
        limit: 100,
        label_filters: channelFilters(),
      });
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
          label_filters: channelFilters(),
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
        if (selected())
          history.replaceState(
            null,
            "",
            channelHash(selected(), undefined, filters()),
          );
        setError((e as Error).message);
      }
    }
  }
  async function run(req: Request, after?: (result: Result) => void) {
    setBusy(true);
    setError("");
    try {
      const result = await action(req);
      if (
        req.op === "label" &&
        result.message &&
        result.message.id === thread()?.id
      )
        setThread(result.message);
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
  function showChannel(id: string, root?: string, labels: string[] = []) {
    if (
      id !== selected() ||
      JSON.stringify(labels) !== JSON.stringify(filters())
    ) {
      ++readGeneration;
      setMessages(reconcile([]));
      setHasOlder(false);
      batch(() => {
        setSelected(id);
        setFilters(labels);
      });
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
      showChannel(route.channel, route.thread, route.filters);
    } else {
      showChannel("");
      setError("This conversation is unavailable or you don't have access.");
    }
  }
  function selectChannel(id: string, root?: string) {
    navigate(channelHash(id, root));
  }
  function applyFilters(labels: string[]) {
    navigate(channelHash(selected(), undefined, labels));
  }
  function addFilter(label: string) {
    if (filters().includes(label)) return applyFilters(filters());
    if (filters().length >= 16)
      return setError("Remove a filter before adding another.");
    applyFilters([...filters(), label]);
  }
  function editLabels(message: Message) {
    setLabelTarget(message);
    setDialog("labels");
  }
  function closeThread(replace = false) {
    if (selected())
      navigate(channelHash(selected(), undefined, filters()), replace);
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
        label_filters: channelFilters(),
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
    on([selected, filters], ([id]) => {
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
      refreshVisible();
    };
    source.onmessage = refreshVisible;
    function refreshVisible() {
      void refresh();
      if (selected()) {
        void read();
        if (thread()) void openThread(selected(), thread()!.id);
      }
    }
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
  const scheduleRead = createReadSync(
    () => {
      const activeChannel = channel();
      if (view() !== "conversation" || dialog() || mobile() || !activeChannel)
        return;
      return {
        channel: activeChannel,
        notifications: state().notifications,
        latest: filters().length ? undefined : messages.at(-1),
        channelPanel: historyPanel,
        threadPanel: thread() ? threadPanel : undefined,
      };
    },
    refresh,
    setError,
  );
  createEffect(
    on(
      [state, selected, dialog, mobile, roots, thread, openReplies],
      scheduleRead,
    ),
  );
  const channelName = () => channel()?.name ?? "Conversations";
  function closeDialog() {
    setDialog(null);
    setLabelTarget(undefined);
    setError("");
  }
  async function createChannel(request: Request) {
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
          <strong>Hive</strong>
          <button
            class="icon-button mobile-menu side-close"
            aria-label="Close navigation"
            onClick={() => setMobile(false)}
          >
            <X size={16} />
          </button>
        </div>
        <div class="side-scroll">
          <button
            class="quick-open"
            onClick={() => {
              setDialog("quick");
            }}
          >
            <Search size={16} />
            Quick switcher<kbd>{modifierKey} K</kbd>
          </button>
          <button
            class={"nav-button " + (view() === "inbox" ? "active" : "")}
            onClick={() => navigate("#/inbox")}
          >
            <Inbox size={16} />
            <span>Inbox</span>
            <Show when={(state().notifications || []).length}>
              <b>{state().notifications?.length}</b>
            </Show>
          </button>
          <button
            class={"nav-button " + (view() === "agents" ? "active" : "")}
            onClick={() => navigate("#/agents")}
          >
            <Users size={16} />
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
          <For each={channels().filter((c) => !c.archived)}>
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
                {c.kind === "private" ? <Lock size={16} /> : <Hash size={16} />}
                <span>{c.name}</span>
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
          <Settings size={16} />
          <span>Settings</span>
        </button>
        <div class="side-bottom">
          <Avatar person={state().me} />
          <div>
            <strong>{state().me?.name || "Connecting…"}</strong>
            <small>{connected() ? "Connected to Hive" : "Reconnecting"}</small>
          </div>
          <ThemeShortcut theme={theme} />
        </div>
      </aside>
      <main class="main" classList={{ "thread-open": !!thread() }}>
        <header class="topbar">
          <button
            class="icon-button mobile-menu"
            aria-label="Open navigation"
            onClick={() => setMobile(!mobile())}
          >
            <Menu size={16} />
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
            <Show when={channel()} fallback={<h1>Conversations</h1>}>
              <span class="channel-symbol">
                {channel()?.archived ? (
                  <Archive size={16} />
                ) : channel()?.kind === "private" ? (
                  <Lock size={16} />
                ) : (
                  <Hash size={16} />
                )}
              </span>
              <div>
                <h1>{channelName()}</h1>
                <p>
                  {channel()?.kind === "private"
                    ? "Private channel"
                    : "Public channel"}{" "}
                  · {members().length}{" "}
                  {members().length === 1 ? "member" : "members"}
                  <Show when={active() && !channel()?.archived}>
                    <span class="presence-count"> · {active()} online</span>
                  </Show>
                  <Show when={listening().size > 0 && !channel()?.archived}>
                    <span class="presence-count">
                      {" "}
                      · {listening().size} listening
                    </span>
                  </Show>
                  <Show when={channel()?.archived}> · Archived</Show>
                </p>
              </div>
              <div class="spacer" />
              <button
                class="icon-button"
                aria-pressed={filters().length > 0}
                title="Filter by label"
                aria-label="Filter by label"
                onClick={() => setDialog("filters")}
              >
                <ListFilter size={17} />
              </button>
              <CopyLink
                hash={channelHash(selected(), undefined, filters())}
                label="Copy conversation link"
                onError={setError}
              />
              <button
                class="icon-button"
                title="Members"
                aria-label="Members"
                onClick={() => setDialog("members")}
              >
                <Users size={16} />
              </button>
              <button
                class="icon-button"
                title="Channel settings"
                aria-label="Channel settings"
                onClick={() => setDialog("channel-settings")}
              >
                <Settings size={16} />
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
                        browse={() => setDialog("quick")}
                        hasChannels={channels().length > 0}
                      />
                    }
                  >
                    <Show when={filters().length > 0}>
                      <div class="filter-bar" aria-label="Active filters">
                        <For each={filters()}>
                          {(filter) => (
                            <button
                              class="label-chip"
                              title={"Remove filter " + filter}
                              aria-label={"Remove filter " + filter}
                              onClick={() =>
                                applyFilters(
                                  filters().filter((value) => value !== filter),
                                )
                              }
                            >
                              <span>{filter}</span>
                              <X size={12} />
                            </button>
                          )}
                        </For>
                        <button
                          class="text-button"
                          onClick={() => applyFilters([])}
                        >
                          Clear filters
                        </button>
                      </div>
                    </Show>
                    <div
                      class="history"
                      ref={(el) => {
                        historyPanel = el;
                      }}
                    >
                      <Show
                        when={
                          (!messages.length && !filters().length) || !writable()
                        }
                      >
                        <div class="channel-intro">
                          <div class="hash">
                            <Show
                              when={channel()?.kind === "private"}
                              fallback={<Hash size={16} />}
                            >
                              <Lock size={16} />
                            </Show>
                          </div>
                          <h2>{channelName()}</h2>
                          <p>
                            {channel()?.archived
                              ? "This channel is archived. Its history remains available."
                              : "Replies are grouped into threads."}
                          </p>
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
                                : filters().length
                                  ? "No matching threads"
                                  : "No messages yet"}
                            </strong>
                            {messages.length
                              ? "Load earlier messages to find the start of these threads."
                              : filters().length
                                ? "Change or clear the label filters."
                                : "Start the conversation with your team."}
                          </div>
                        }
                      >
                        <For each={roots()}>
                          {(m) => (
                            <MessageRow
                              message={m}
                              editLabels={editLabels}
                              filter={addFilter}
                              active={thread()?.id === m.id}
                              canReply={writable()}
                              person={person}
                              replies={replies}
                              open={(message) =>
                                navigate(
                                  channelHash(
                                    selected(),
                                    message.id,
                                    filters(),
                                  ),
                                )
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
                            listening={listening()}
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
                <Show when={thread()}>
                  {(t) => (
                    <aside class="thread">
                      <div class="panel-head">
                        <div class="thread-title">
                          <strong>Thread</strong>
                          <span class="reply-count">
                            {openReplies().length}
                            {threadMore() ? "+" : ""}{" "}
                            {openReplies().length === 1 ? "reply" : "replies"}
                          </span>
                          <span class="thread-channel">{channelName()}</span>
                        </div>
                        <CopyLink
                          hash={channelHash(selected(), t().id, filters())}
                          label="Copy thread link"
                          onError={setError}
                        />
                        <button
                          class="icon-button thread-close"
                          aria-label="Close thread"
                          onClick={() => closeThread()}
                        >
                          <ArrowLeft class="back-icon" size={16} />
                          <X class="close-icon" size={16} />
                        </button>
                      </div>
                      <div class="history" ref={threadPanel}>
                        <MessageRow
                          message={t()}
                          editLabels={editLabels}
                          filter={addFilter}
                          threaded
                          person={person}
                          replies={replies}
                          open={() => {}}
                        />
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
                              listening={listening()}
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
                  theme={theme}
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
              dialog() === "labels"
                ? "Thread labels"
                : dialog() === "filters"
                  ? "Filter by label"
                  : dialog() === "quick"
                    ? "Quick switcher"
                    : dialog() === "channel"
                      ? "Create a channel"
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
            <Show when={dialog() === "labels" || dialog() === "filters"}>
              <LabelDialog
                message={dialog() === "labels" ? labelTarget() : undefined}
                writable={writable()}
                person={person}
                filters={filters()}
                apply={applyFilters}
                busy={busy()}
                run={run}
                close={closeDialog}
              />
            </Show>
            <Show when={dialog() === "quick"}>
              <QuickSwitcher
                channels={channels()}
                select={selectChannel}
                close={closeDialog}
              />
            </Show>
            <Show when={dialog() === "channel"}>
              <NewChannel
                busy={busy()}
                close={closeDialog}
                create={createChannel}
              />
            </Show>
            <Show when={dialog() === "members" && channel()}>
              {(current) => (
                <ChannelMembers
                  listening={listening()}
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
                  lastMessage={
                    filters().length ? undefined : messages.at(-1)?.id
                  }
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
