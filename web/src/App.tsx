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
  const [replyingTo, setReplyingTo] = createSignal<Message>();
  const [linked, setLinked] = createSignal<string>();
  const [hasNewer, setHasNewer] = createSignal(false);
  let scrollToLink = false;
  const [hasOlder, setHasOlder] = createSignal(false);
  const [filters, setFilters] = createSignal<string[]>([]);
  const [labelTarget, setLabelTarget] = createSignal<Message>();
  const channelFilters = () => (filters().length ? filters() : undefined);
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
      const target = linked();
      const result = await action({
        op: "read",
        channel: id,
        limit: 100,
        label_filters: channelFilters(),
      });
      let page = result.messages || [];
      let newer = false;
      // Jump directly to an old permalink without walking every intervening page.
      if (
        target &&
        (scrollToLink || hasNewer()) &&
        page.length === 100 &&
        BigInt(page[0].id) > BigInt(target)
      ) {
        const previous = await action({
          op: "read",
          channel: id,
          label_filters: channelFilters(),
          before: String(BigInt(target) + 1n),
          limit: 100,
        });
        page = previous.messages || [];
        newer = true;
      }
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
        setHasNewer(newer);
        if (target && scrollToLink) {
          scrollToLink = false;
          if (!latest.some((m) => m.id === target))
            setError("This message is no longer available.");
          else
            queueMicrotask(() => {
              if (el === historyPanel && target === linked())
                el?.querySelector(".active-message")?.scrollIntoView?.({
                  block: "center",
                });
            });
        } else if (el && stick)
          queueMicrotask(() => {
            if (el === historyPanel) el.scrollTop = el.scrollHeight;
          });
      }
    } catch (e) {
      if (generation === readGeneration) {
        setMessages(reconcile([]));
        setError((e as Error).message);
      }
    }
  }
  async function run(req: Request, after?: (result: Result) => void) {
    setBusy(true);
    setError("");
    try {
      const result = await action(req);
      if (req.op === "send" && req.channel === selected() && linked()) {
        history.replaceState(
          null,
          "",
          channelHash(selected(), undefined, filters()),
        );
        setLinked(undefined);
        scrollToLink = false;
        if (hasNewer()) {
          setMessages(reconcile([]));
          setHasNewer(false);
        }
      }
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
  function showChannel(id: string, message?: string, labels: string[] = []) {
    if (id !== selected()) setReplyingTo(undefined);
    if (
      id !== selected() ||
      hasNewer() ||
      JSON.stringify(labels) !== JSON.stringify(filters())
    ) {
      ++readGeneration;
      setMessages(reconcile([]));
      setHasOlder(false);
      setHasNewer(false);
    }
    scrollToLink = !!message;
    batch(() => {
      setSelected(id);
      setLinked(message);
      setFilters(labels);
      setView("conversation");
    });
  }
  function navigate(hash: string) {
    if (location.hash !== hash) history.pushState(null, "", hash);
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
      showChannel(route.channel, route.message, route.filters);
    } else {
      showChannel("");
      setError("This conversation is unavailable or you don't have access.");
    }
  }
  function selectChannel(id: string, message?: string) {
    navigate(channelHash(id, message));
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
        setReplyingTo(undefined);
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
  const scheduleRead = createReadSync(
    () => {
      const activeChannel = channel();
      if (view() !== "conversation" || dialog() || mobile() || !activeChannel)
        return;
      return {
        channel: activeChannel,
        notifications: state().notifications,
        latest: hasNewer() || filters().length ? undefined : messages.at(-1),
        channelPanel: historyPanel,
      };
    },
    refresh,
    setError,
  );
  createEffect(
    on(
      [
        state,
        selected,
        dialog,
        mobile,
        () => messages.map((m) => m.id),
        replyingTo,
      ],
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
      <main class="main">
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
                  {channel()?.kind === "private" ? "Private" : "Public"}
                  <span class="channel-word"> channel</span> ·{" "}
                  {members().length}{" "}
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
                <ListFilter size={16} />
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
                              <X size={16} />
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
                              : "Replies quote the original message here in the channel."}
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
                        when={messages.length}
                        fallback={
                          <div class="empty">
                            <strong>
                              {filters().length
                                ? "No matching messages"
                                : "No messages yet"}
                            </strong>
                            {filters().length
                              ? "Change or clear the label filters."
                              : "Start the conversation with your team."}
                          </div>
                        }
                      >
                        <For each={messages}>
                          {(m) => (
                            <MessageRow
                              message={m}
                              editLabels={editLabels}
                              filter={addFilter}
                              active={linked() === m.id}
                              canReply={writable()}
                              person={person}
                              reply={setReplyingTo}
                              openMessage={selectChannel}
                              onError={setError}
                            />
                          )}
                        </For>
                      </Show>
                    </div>
                    <Show when={hasNewer()}>
                      <button
                        class="text-button"
                        onClick={() => applyFilters(filters())}
                      >
                        Jump to latest messages
                      </button>
                    </Show>
                    <Show when={writable()}>
                      <Show when={selected()} keyed>
                        {(id) => (
                          <Composer
                            participants={members()}
                            listening={listening()}
                            channelId={id}
                            replyingTo={replyingTo()}
                            cancelReply={() => setReplyingTo(undefined)}
                            person={person}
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
                ? "Message labels"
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
                    filters().length || hasNewer()
                      ? undefined
                      : messages.at(-1)?.id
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
