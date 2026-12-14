import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@solidjs/testing-library";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "./App";
import { action } from "./api";
vi.mock("./api", () => ({ action: vi.fn() }));
const me = {
  id: "alice",
  name: "Alice",
  handle: "alice",
  role: "member",
  presence: "online",
  last_seen: "",
};
const message = {
  id: "1",
  channel_id: "c1",
  author_id: "alice",
  text: "Hello",
  created_at: "2026-12-13T10:00:00Z",
};
class Events {
  static current: Events;
  constructor() {
    Events.current = this;
  }
  onopen: (() => void) | null = null;
  onmessage: (() => void) | null = null;
  onerror: (() => void) | null = null;
  close() {}
}
beforeEach(() => {
  vi.stubGlobal("EventSource", Events);
  vi.mocked(action).mockImplementation(async (req) =>
    req.op === "state"
      ? {
          me,
          participants: [me],
          channels: [
            {
              id: "c1",
              name: "backend",
              kind: "public",
              members: ["alice"],
              unread: 0,
            },
          ],
          notifications: [{ id: "n1", kind: "mention", message }],
        }
      : req.op === "read"
        ? { messages: [message] }
        : {},
  );
});
afterEach(() => {
  cleanup();
  history.replaceState(null, "", "/");
  vi.clearAllMocks();
  vi.unstubAllGlobals();
});
describe("Shared workspace links", () => {
  it("opens a linked thread without reading the default conversation first", async () => {
    history.replaceState(null, "", "#/channel/c2/thread/17");
    const channel = { kind: "public" as const, members: [me.id], unread: 0 };
    const root = {
      ...message,
      id: "17",
      channel_id: "c2",
      text: "Linked root",
    };
    vi.mocked(action).mockImplementation(async (req) =>
      req.op === "state"
        ? {
            me,
            participants: [me],
            channels: [
              { ...channel, id: "c1", name: "backend" },
              { ...channel, id: "c2", name: "frontend" },
            ],
          }
        : { messages: req.thread === "17" ? [root] : [] },
    );
    render(() => <App />);
    expect(await screen.findByText("Linked root")).toBeTruthy();
    expect(action).not.toHaveBeenCalledWith(
      expect.objectContaining({ op: "read", channel: "c1" }),
    );
    fireEvent.click(screen.getByLabelText("Close thread"));
    expect(location.hash).toBe("#/channel/c2");
  });

  it("does not read an inaccessible link or silently select another channel", async () => {
    history.replaceState(null, "", "#/channel/missing/thread/1");
    render(() => <App />);
    await screen.findByRole("button", { name: "backend" });
    expect(action).not.toHaveBeenCalledWith(
      expect.objectContaining({ op: "read" }),
    );
    expect(screen.queryByLabelText("Write a message")).toBeNull();
    fireEvent.click(screen.getByText("backend"));
    expect(await screen.findByText("Hello")).toBeTruthy();
    expect(location.hash).toBe("#/channel/c1");
  });

  it.each([
    ["inbox", "Inbox"],
    ["agents", "Agents and members"],
    ["settings", "Settings"],
  ])("restores the %s page on reload", async (page, name) => {
    history.replaceState(null, "", `#/${page}`);
    render(() => <App />);
    await screen.findByRole("heading", { name, level: 2 });
    expect(location.hash).toBe(`#/${page}`);
  });
});

describe("Hive workspace", () => {
  it("displays server messages and opens their thread", async () => {
    render(() => <App />);
    expect(await screen.findByText("Hello")).toBeTruthy();
    fireEvent.click(screen.getByText("Reply in thread"));
    expect(screen.getByText("Thread")).toBeTruthy();
    expect(location.hash).toBe("#/channel/c1/thread/1");
  });
  it("opens a notification thread even when its root is outside the current page", async () => {
    const reply = { ...message, id: "101", thread: "1" };
    vi.mocked(action).mockImplementation(async (req) =>
      req.op === "state"
        ? {
            me,
            participants: [me],
            channels: [
              {
                id: "c1",
                name: "backend",
                kind: "public",
                members: ["alice"],
                unread: 0,
              },
            ],
            notifications: [{ id: "n1", kind: "reply", message: reply }],
          }
        : req.op === "read"
          ? { messages: req.thread ? [message, reply] : [reply] }
          : {},
    );
    render(() => <App />);
    fireEvent.click(await screen.findByText("Inbox"));
    fireEvent.click(await screen.findByText("Open"));
    await waitFor(() => expect(screen.getByText("Thread")).toBeTruthy());
    expect(location.hash).toBe("#/channel/c1/thread/1");
    expect(action).toHaveBeenCalledWith(
      expect.objectContaining({ op: "read", channel: "c1", thread: "1" }),
    );
    history.back();
    await screen.findByRole("heading", { name: "Inbox", level: 2 });
    expect(location.hash).toBe("#/inbox");
    history.forward();
    await screen.findByText("Thread");
    expect(location.hash).toBe("#/channel/c1/thread/1");
  });
  it("does not carry a draft to another channel", async () => {
    vi.mocked(action).mockImplementation(async (req) =>
      req.op === "state"
        ? {
            me,
            participants: [me],
            channels: [
              {
                id: "c1",
                name: "backend",
                kind: "public",
                members: ["alice"],
                unread: 0,
              },
              {
                id: "c2",
                name: "frontend",
                kind: "public",
                members: ["alice"],
                unread: 0,
              },
            ],
          }
        : req.op === "read"
          ? { messages: [message] }
          : {},
    );
    render(() => <App />);
    const input = (await screen.findByLabelText(
      "Write a message",
    )) as HTMLTextAreaElement;
    fireEvent.input(input, { target: { value: "private draft" } });
    fireEvent.click(screen.getByText("frontend"));
    await waitFor(() =>
      expect(
        (screen.getByLabelText("Write a message") as HTMLTextAreaElement).value,
      ).toBe(""),
    );
  });
  it("clears the conversation, thread and draft after access is lost", async () => {
    render(() => <App />);
    expect(await screen.findByText("Hello")).toBeTruthy();
    fireEvent.click(screen.getByText("Reply in thread"));
    vi.mocked(action).mockImplementation(async (req) =>
      req.op === "state"
        ? { me, participants: [me], channels: [] }
        : { messages: [message] },
    );
    Events.current.onmessage?.();
    await waitFor(() => expect(screen.queryByText("Hello")).toBeNull());
    expect(screen.queryByText("Thread")).toBeNull();
    expect(screen.queryByLabelText("Write a message")).toBeNull();
  });
  it("opens the quick switcher with the keyboard and filters conversations", async () => {
    render(() => <App />);
    await screen.findByText("Hello");
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    expect(screen.getByRole("dialog", { name: "Quick switcher" })).toBeTruthy();
    fireEvent.input(screen.getByLabelText("Conversation"), {
      target: { value: "absent" },
    });
    expect(screen.queryByRole("button", { name: "backend" })).toBeTruthy(); // sidebar navigation remains available
    expect(screen.queryByRole("dialog")?.textContent).not.toContain("backend");
  });
  it("preserves loaded pages when an event invalidates the conversation", async () => {
    const latest = Array.from({ length: 100 }, (_, i) => ({
      ...message,
      id: String(i + 2),
      text: `Message ${i + 2}`,
    }));
    const older = { ...message, id: "1", text: "Older message" };
    vi.mocked(action).mockImplementation(async (req) =>
      req.op === "state"
        ? {
            me,
            participants: [me],
            channels: [
              {
                id: "c1",
                name: "backend",
                kind: "public",
                members: ["alice"],
                unread: 0,
              },
            ],
          }
        : req.op === "read"
          ? { messages: req.before ? [older] : latest }
          : {},
    );
    render(() => <App />);
    fireEvent.click(await screen.findByText("Load earlier messages"));
    expect(await screen.findByText("Older message")).toBeTruthy();
    Events.current.onmessage?.();
    await waitFor(() =>
      expect(
        vi
          .mocked(action)
          .mock.calls.filter(([r]) => r.op === "read" && !!r.before).length,
      ).toBeGreaterThan(1),
    );
    expect(screen.getByText("Older message")).toBeTruthy();
  });
  it("preserves additional thread replies after an event", async () => {
    const replies = Array.from({ length: 99 }, (_, i) => ({
      ...message,
      id: String(i + 2),
      thread: "1",
      text: `Reply ${i + 2}`,
    }));
    const last = {
      ...message,
      id: "101",
      thread: "1",
      text: "Additional reply",
    };
    vi.mocked(action).mockImplementation(async (req) =>
      req.op === "state"
        ? {
            me,
            participants: [me],
            channels: [
              {
                id: "c1",
                name: "backend",
                kind: "public",
                members: ["alice"],
                unread: 0,
              },
            ],
          }
        : req.op === "read"
          ? {
              messages: req.thread
                ? req.after === "0"
                  ? [message, ...replies]
                  : [last]
                : [message],
            }
          : {},
    );
    render(() => <App />);
    fireEvent.click(await screen.findByText("Reply in thread"));
    fireEvent.click(await screen.findByText("Load more replies"));
    expect(await screen.findByText("Additional reply")).toBeTruthy();
    Events.current.onmessage?.();
    await waitFor(() =>
      expect(
        vi
          .mocked(action)
          .mock.calls.filter(([r]) => r.thread === "1" && r.after === "100")
          .length,
      ).toBeGreaterThan(1),
    );
    expect(screen.getByText("Additional reply")).toBeTruthy();
  });
  it("closes a thread when its root has expired", async () => {
    render(() => <App />);
    await screen.findByText("Hello");
    fireEvent.click(screen.getByText("Reply in thread"));
    await waitFor(() => expect(screen.getByText("Thread")).toBeTruthy());
    vi.mocked(action).mockImplementation(async (req) =>
      req.op === "state"
        ? {
            me,
            participants: [me],
            channels: [
              {
                id: "c1",
                name: "backend",
                kind: "public",
                members: ["alice"],
                unread: 0,
              },
            ],
          }
        : { messages: [] },
    );
    Events.current.onmessage?.();
    await waitFor(() => expect(screen.queryByText("Thread")).toBeNull());
    expect(location.hash).toBe("#/channel/c1");
  });
  it("acknowledges a notification explicitly", async () => {
    render(() => <App />);
    fireEvent.click(await screen.findByText("Inbox"));
    fireEvent.click(await screen.findByLabelText("Acknowledge notification"));
    await waitFor(() =>
      expect(action).toHaveBeenCalledWith({ op: "ack", notification: "n1" }),
    );
  });
});

it("does not refetch when only the message list changes", async () => {
  let reads = 0;
  vi.mocked(action).mockImplementation(async (req) => {
    if (req.op === "state")
      return {
        me,
        participants: [me],
        channels: [
          {
            id: "c1",
            name: "backend",
            kind: "public",
            members: ["alice"],
            unread: 0,
          },
        ],
      };
    if (req.op === "read" && ++reads === 1)
      return { messages: [{ ...message }] };
    return new Promise(() => {});
  });
  render(() => <App />);
  await screen.findByText("Hello");
  expect(reads).toBe(1);
});

it("shows the stable handle and activity of a renamed agent", async () => {
  const agent = {
    ...me,
    id: "agent1",
    name: "API review",
    handle: "codex-team",
    owner_id: "alice",
    role: "agent",
    status: "working",
    detail: "Reviewing the migration",
  };
  vi.mocked(action).mockImplementation(async (req) =>
    req.op === "state"
      ? {
          me,
          participants: [me, agent],
          channels: [
            {
              id: "c1",
              name: "backend",
              kind: "public",
              members: ["alice", "agent1"],
              listening: ["agent1"],
              label_listeners: [
                {
                  participant_id: "agent1",
                  label_filters: ["area=api", "status=open"],
                },
              ],
              unread: 0,
            },
          ],
        }
      : { messages: [{ ...message, author_id: "agent1" }] },
  );
  render(() => <App />);
  await screen.findByText("Hello");
  expect(screen.getByText("· Agent for Alice")).toBeTruthy();
  fireEvent.click(screen.getByText("API review"));
  expect(screen.getByText("@codex-team")).toBeTruthy();
  fireEvent.click(screen.getByLabelText("Members"));
  expect(screen.getByText("Reviewing the migration")).toBeTruthy();
  expect(
    screen.getByText("Watching labels").parentElement?.textContent,
  ).toContain("area=api");
  expect(screen.getByText("status=open")).toBeTruthy();
  expect(screen.getByText("Listening").parentElement?.textContent).toContain(
    "Working",
  );
});

it("opens the first quick result with Enter and allows viewing archives", async () => {
  vi.mocked(action).mockImplementation(async (req) =>
    req.op === "state"
      ? {
          me,
          participants: [me],
          channels: [
            {
              id: "c1",
              name: "backend",
              kind: "public",
              members: ["alice"],
              unread: 0,
            },
            {
              id: "c2",
              name: "archived",
              kind: "public",
              members: ["alice"],
              unread: 0,
              archived: true,
            },
          ],
        }
      : {
          messages: [
            {
              ...message,
              text: req.channel === "c2" ? "Preserved history" : "Hello",
            },
          ],
        },
  );
  render(() => <App />);
  await screen.findByText("Hello");
  fireEvent.keyDown(window, { key: "k", ctrlKey: true });
  const search = screen.getByLabelText("Conversation");
  fireEvent.input(search, { target: { value: "archived" } });
  fireEvent.keyDown(search, { key: "Enter" });
  expect(await screen.findByText("Preserved history")).toBeTruthy();
  expect(screen.queryByLabelText("Write a message")).toBeNull();
});

it("separates profile and channel editors and restores the saved status", async () => {
  const actor = { ...me, status: "working", detail: "Reviewing tests" };
  vi.mocked(action).mockImplementation(async () => ({
    me: actor,
    participants: [actor],
  }));
  render(() => <App />);
  await screen.findByText("Start a conversation");
  fireEvent.click(screen.getByRole("button", { name: "Settings" }));
  expect(
    (screen.getByLabelText("Status detail") as HTMLInputElement).value,
  ).toBe(actor.detail);
  const name = screen.getByLabelText("Display name");
  fireEvent.input(name, { target: { value: "Alice Martin" } });
  fireEvent.click(screen.getByLabelText("Create a channel"));
  expect(
    (screen.getByLabelText("Channel name") as HTMLInputElement).value,
  ).toBe("");
});

it("closes the thread and clears archived channel content before selecting another channel", async () => {
  let archived = false;
  vi.stubGlobal("confirm", () => true);
  vi.mocked(action).mockImplementation(async (req) => {
    if (req.op === "archive") archived = true;
    if (req.op === "state")
      return {
        me,
        participants: [me],
        channels: [
          {
            id: "c1",
            name: "archived",
            kind: "private",
            members: ["alice"],
            admins: ["alice"],
            unread: 0,
            archived,
          },
          {
            id: "c2",
            name: "next",
            kind: "public",
            members: ["alice"],
            unread: 0,
          },
        ],
      };
    if (req.op === "read")
      return {
        messages:
          req.channel === "c1"
            ? [message]
            : [
                {
                  ...message,
                  id: "2",
                  channel_id: "c2",
                  text: "Another channel",
                },
              ],
      };
    return {};
  });
  render(() => <App />);
  fireEvent.click(await screen.findByText("Reply in thread"));
  await screen.findByText("Thread");
  fireEvent.click(screen.getByLabelText("Channel settings"));
  fireEvent.click(screen.getByText("Archive channel"));
  await screen.findByText("Another channel");
  expect(screen.queryByText("Hello")).toBeNull();
  expect(screen.queryByText("Thread")).toBeNull();
});

it("opens a notification root even when the visible page is newer", async () => {
  vi.mocked(action).mockImplementation(async (req) => {
    if (req.op === "state")
      return {
        me,
        participants: [me],
        channels: [
          {
            id: "c1",
            name: "backend",
            kind: "public",
            members: ["alice"],
            unread: 0,
          },
        ],
        notifications: [{ id: "n1", kind: "mention", message }],
      };
    if (req.op === "read")
      return {
        messages: req.thread
          ? [message]
          : [{ ...message, id: "201", text: "Recent message" }],
      };
    return {};
  });
  render(() => <App />);
  await screen.findByText("Recent message");
  fireEvent.click(screen.getByText("Inbox"));
  fireEvent.click(await screen.findByText("Open"));
  await screen.findByText("Thread");
  expect(screen.getByText("Hello")).toBeTruthy();
});

it("lets a nonmember view a public thread without a reply composer on mobile", async () => {
  Object.defineProperty(window, "innerWidth", {
    configurable: true,
    value: 390,
  });
  vi.mocked(action).mockImplementation(async (req) =>
    req.op === "state"
      ? {
          me,
          participants: [me],
          channels: [
            {
              id: "c1",
              name: "news",
              kind: "public",
              members: ["agent", "other"],
              unread: 0,
            },
          ],
        }
      : req.op === "read"
        ? { messages: [message] }
        : {},
  );
  render(() => <App />);
  fireEvent.click(await screen.findByRole("button", { name: /news/ }));
  fireEvent.click(await screen.findByRole("button", { name: "View thread" }));
  expect(screen.getByText("Thread")).toBeTruthy();
  expect(screen.getByText("0 replies")).toBeTruthy();
  expect(screen.queryByLabelText("Reply in thread")).toBeNull();
});

it("keeps expanded metadata open when a refresh returns the same post", async () => {
  let reads = 0;
  vi.mocked(action).mockImplementation(async (req) => {
    if (req.op === "state")
      return {
        me,
        participants: [me],
        channels: [
          {
            id: "c1",
            name: "backend",
            kind: "public",
            members: ["alice"],
            unread: 0,
          },
        ],
      };
    if (req.op === "read") {
      const first = { ...message, metadata: { run: 142 } };
      return {
        messages:
          ++reads === 1
            ? [first]
            : [first, { ...message, id: "2", text: "Next post" }],
      };
    }
    return {};
  });
  render(() => <App />);
  const details = (await screen.findByText("JSON metadata")).closest(
    "details",
  )!;
  details.open = true;
  Events.current.onmessage?.();
  await screen.findByText("Next post");
  expect(screen.getByText("JSON metadata").closest("details")!.open).toBe(true);
});

it("shows a failed create in the active dialog and retains the channel name", async () => {
  render(() => <App />);
  await screen.findByText("Hello");
  fireEvent.click(screen.getByLabelText("Create a channel"));
  const input = screen.getByLabelText("Channel name") as HTMLInputElement;
  fireEvent.input(input, { target: { value: "backend" } });
  vi.mocked(action).mockRejectedValueOnce(
    new Error("channel name already in use"),
  );
  fireEvent.submit(input.form!);
  const alert = await screen.findByRole("alert");
  expect(alert.closest('[role="dialog"]')).toBeTruthy();
  expect(input.value).toBe("backend");
});

it("shows an existing retention override without silently resetting it", async () => {
  vi.mocked(action).mockImplementation(async (req) =>
    req.op === "state"
      ? {
          me,
          participants: [me],
          channels: [
            {
              id: "c1",
              name: "backend",
              kind: "public",
              members: ["alice"],
              admins: ["alice"],
              unread: 0,
              retention_days: 7,
            },
          ],
        }
      : { messages: [message] },
  );
  render(() => <App />);
  await screen.findByText("Hello");
  fireEvent.click(screen.getByLabelText("Channel settings"));
  const input = screen.getByRole("spinbutton") as HTMLInputElement;
  const save = screen.getByText("Save retention") as HTMLButtonElement;
  expect(input.value).toBe("7");
  expect(save.disabled).toBe(true);
  fireEvent.input(input, { target: { value: "0" } });
  fireEvent.click(save);
  expect(action).toHaveBeenCalledWith({
    op: "retention",
    channel: "c1",
    retention_days: 0,
  });
});

it("requires a private channel owner to be invited before their agent", async () => {
  const bruno = { ...me, id: "b", name: "Bruno", handle: "bruno" };
  const agent = {
    ...me,
    id: "a",
    name: "Reviewer",
    handle: "reviewer",
    owner_id: "b",
    role: "agent",
  };
  vi.mocked(action).mockImplementation(async (req) =>
    req.op === "state"
      ? {
          me,
          participants: [me, bruno, agent],
          channels: [
            {
              id: "c1",
              name: "backend",
              kind: "private",
              members: ["alice"],
              admins: ["alice"],
              unread: 0,
            },
          ],
        }
      : { messages: [message] },
  );
  render(() => <App />);
  await screen.findByText("Hello");
  fireEvent.click(screen.getByLabelText("Members"));
  const option = screen.getByRole("option", {
    name: /Reviewer/,
  }) as HTMLOptionElement;
  expect(option.disabled).toBe(true);
  expect(option.textContent).toContain("Invite Bruno first");
});

it("displays a one-day workspace retention policy in the singular", async () => {
  const admin = { ...me, role: "admin" };
  vi.mocked(action).mockResolvedValue({
    me: admin,
    participants: [admin],
    retention_days: 1,
  });
  render(() => <App />);
  await screen.findByText("Start a conversation");
  fireEvent.click(screen.getByRole("button", { name: "Settings" }));
  expect(screen.getByText(/1 day\./)).toBeTruthy();
});

describe("Conversation labels", () => {
  it("applies a saved label to the open thread without waiting for SSE", async () => {
    history.replaceState(null, "", "#/channel/c1/thread/1");
    render(() => <App />);
    await screen.findByLabelText("Close thread");
    Events.current.onerror?.();
    const thread = document.querySelector(".thread")!;
    fireEvent.click(thread.querySelector(".message-labels")!);
    fireEvent.input(screen.getByLabelText("Label key 1"), {
      target: { value: "area" },
    });
    fireEvent.input(screen.getByLabelText("Label value 1"), {
      target: { value: "web" },
    });
    vi.mocked(action).mockResolvedValueOnce({
      message: { ...message, labels: { area: "web" } },
    });
    fireEvent.click(screen.getByText("Save labels"));
    await waitFor(() =>
      expect(thread.querySelector(".label-chip")?.textContent).toBe("area=web"),
    );
  });

  it("uses channel filters in links, history and server reads", async () => {
    render(() => <App />);
    await screen.findByText("Hello");
    fireEvent.click(screen.getByLabelText("Filter by label"));
    fireEvent.input(screen.getByLabelText("Label key 1"), {
      target: { value: "area" },
    });
    fireEvent.input(screen.getByLabelText("Label value 1"), {
      target: { value: "A & B=x" },
    });
    fireEvent.click(screen.getByText("Add filter"));
    fireEvent.input(screen.getByLabelText("Label key 2"), {
      target: { value: "priority" },
    });
    fireEvent.click(screen.getByText("Apply filters"));
    const query = "?label=area%3DA+%26+B%3Dx&label=priority";
    expect(location.hash).toBe("#/channel/c1" + query);
    await screen.findByText("Hello");
    expect(action).toHaveBeenCalledWith(
      expect.objectContaining({
        op: "read",
        channel: "c1",
        label_filters: ["area=A & B=x", "priority"],
      }),
    );
    fireEvent.click(screen.getByText("Reply in thread"));
    await screen.findByText("Thread");
    expect(location.hash).toBe("#/channel/c1/thread/1" + query);
    fireEvent.click(screen.getByLabelText("Close thread"));
    expect(location.hash).toBe("#/channel/c1" + query);
    fireEvent.click(screen.getByText("Clear filters"));
    expect(location.hash).toBe("#/channel/c1");
    history.back();
    await screen.findByText("Clear filters");
    expect(location.hash).toBe("#/channel/c1" + query);
    history.forward();
    await waitFor(() => expect(screen.queryByText("Clear filters")).toBeNull());
    expect(location.hash).toBe("#/channel/c1");
  });

  it("preserves filters when loading earlier messages and disables mark-all", async () => {
    history.replaceState(null, "", "#/channel/c1?label=type%3Dbug");
    vi.mocked(action).mockImplementation(async (req) => {
      if (req.op === "state")
        return {
          me,
          participants: [me],
          channels: [
            {
              id: "c1",
              name: "backend",
              kind: "public",
              members: ["alice"],
              unread: 2,
            },
          ],
        };
      return {
        messages: req.before
          ? [message]
          : Array.from({ length: 100 }, (_, i) => ({
              ...message,
              id: String(i + 2),
            })),
      };
    });
    render(() => <App />);
    fireEvent.click(await screen.findByText("Load earlier messages"));
    expect(action).toHaveBeenCalledWith(
      expect.objectContaining({ before: "2", label_filters: ["type=bug"] }),
    );
    fireEvent.click(screen.getByLabelText("Channel settings"));
    expect(
      (
        screen.getByText(
          "Mark channel and threads as read",
        ) as HTMLButtonElement
      ).disabled,
    ).toBe(true);
  });

  it("edits only changed keys and keeps the original conditions after a refresh", async () => {
    let value = "open";
    vi.mocked(action).mockImplementation(async (req) => {
      if (req.op === "state")
        return {
          me,
          participants: [me],
          channels: [
            {
              id: "c1",
              name: "backend",
              kind: "public",
              members: ["alice"],
              unread: 0,
            },
          ],
        };
      if (req.op === "label") throw new Error("Label conflict");
      return {
        messages: [{ ...message, labels: { status: value, area: "web" } }],
      };
    });
    render(() => <App />);
    fireEvent.click(await screen.findByText("Labels"));
    fireEvent.input(screen.getByLabelText("Label value 1"), {
      target: { value: "done" },
    });
    fireEvent.click(screen.getByText("Add label"));
    fireEvent.input(screen.getByLabelText("Label key 3"), {
      target: { value: "priority" },
    });
    fireEvent.input(screen.getByLabelText("Label value 3"), {
      target: { value: "high" },
    });
    value = "review";
    Events.current.onmessage?.();
    await screen.findByTitle("Filter by status=review");
    fireEvent.click(screen.getByText("Save labels"));
    await screen.findByText("Label conflict");
    expect(action).toHaveBeenCalledWith({
      op: "label",
      channel: "c1",
      message: "1",
      labels: { status: "done", priority: "high" },
      unset: [],
      if_labels: { status: "open" },
      if_unset: ["priority"],
    });
    expect(
      (screen.getByLabelText("Label value 1") as HTMLInputElement).value,
    ).toBe("done");
  });

  it("validates message labels and clears them after a successful send", async () => {
    render(() => <App />);
    const input = await screen.findByLabelText("Write a message");
    fireEvent.input(input, { target: { value: "Fix the build" } });
    fireEvent.click(screen.getByLabelText("Add message label"));
    fireEvent.input(screen.getByLabelText("Label key 1"), {
      target: { value: "hive.kind" },
    });
    fireEvent.input(screen.getByLabelText("Label value 1"), {
      target: { value: "bug" },
    });
    fireEvent.click(screen.getByLabelText("Send message"));
    expect(await screen.findByText(/prefix is reserved/)).toBeTruthy();
    expect(action).not.toHaveBeenCalledWith(
      expect.objectContaining({ op: "send" }),
    );
    fireEvent.input(screen.getByLabelText("Label key 1"), {
      target: { value: "type" },
    });
    fireEvent.click(screen.getByLabelText("Send message"));
    await waitFor(() =>
      expect(screen.queryByLabelText("Label key 1")).toBeNull(),
    );
    expect(action).toHaveBeenCalledWith(
      expect.objectContaining({
        op: "send",
        text: "Fix the build",
        labels: { type: "bug" },
      }),
    );
  });
});

it("hides archived agents by default and preserves attribution and membership controls", async () => {
  const agent = {
    ...me,
    id: "agent1",
    name: "Old reviewer",
    handle: "review",
    owner_id: me.id,
    role: "agent",
    presence: "archived",
  };
  vi.mocked(action).mockImplementation(async (req) =>
    req.op === "state"
      ? {
          me,
          participants: [me, agent],
          channels: [
            {
              id: "c1",
              name: "backend",
              kind: "public",
              members: [me.id, agent.id],
              admins: [me.id],
              unread: 0,
            },
          ],
        }
      : { messages: [{ ...message, author_id: agent.id }] },
  );
  render(() => <App />);
  await screen.findByText("Old reviewer");
  expect(document.querySelector(".topbar")?.textContent).toContain("1 member");
  const input = screen.getByLabelText("Write a message");
  fireEvent.input(input, { target: { value: "@rev" } });
  expect(screen.queryByRole("option", { name: /@review/ })).toBeNull();
  fireEvent.click(screen.getByLabelText("Members"));
  expect(screen.queryByLabelText("Remove Old reviewer")).toBeNull();
  fireEvent.click(screen.getByText("Show archived agents (1)"));
  fireEvent.click(screen.getByLabelText("Remove Old reviewer"));
  expect(action).toHaveBeenCalledWith({
    op: "remove",
    channel: "c1",
    target: agent.id,
  });
  fireEvent.click(screen.getByText("Close"));
  fireEvent.click(screen.getByText("Agents and members"));
  await screen.findByText("Show archived agents (1)");
  expect(screen.queryByText(/@review/)).toBeNull();
  fireEvent.click(screen.getByText("Show archived agents (1)"));
  expect(screen.getByText(/@review · Archived/)).toBeTruthy();
  fireEvent.click(screen.getByText("Hide archived agents (1)"));
  expect(screen.queryByText(/@review/)).toBeNull();
});

it("restores a returning agent in channel counts and suggestions on refresh", async () => {
  const agent = {
    ...me,
    id: "agent1",
    name: "Reviewer",
    handle: "review",
    owner_id: me.id,
    role: "agent",
    presence: "archived",
  };
  let returning = false;
  vi.mocked(action).mockImplementation(async (req) =>
    req.op === "state"
      ? {
          me,
          participants: [
            me,
            returning ? { ...agent, presence: "online" } : agent,
          ],
          channels: [
            {
              id: "c1",
              name: "backend",
              kind: "public",
              members: [me.id, agent.id],
              unread: 0,
            },
          ],
        }
      : { messages: [message] },
  );
  render(() => <App />);
  await screen.findByText("Hello");
  expect(document.querySelector(".topbar")?.textContent).toContain("1 member");
  returning = true;
  Events.current.onmessage?.();
  await waitFor(() =>
    expect(document.querySelector(".topbar")?.textContent).toContain(
      "2 members",
    ),
  );
  fireEvent.input(screen.getByLabelText("Write a message"), {
    target: { value: "@rev" },
  });
  expect(screen.getByRole("option", { name: /@review/ })).toBeTruthy();
});
