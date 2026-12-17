import { createSignal, flush } from "solid-js";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@solidjs/testing-library";
import { afterEach, expect, it, vi } from "vitest";
import { Composer } from "./Composer";
afterEach(cleanup);
it("prevents duplicate sends and keeps edits made during the request", async () => {
  let finish!: (value: boolean) => void;
  const send = vi.fn(
    () =>
      new Promise<boolean>((resolve) => {
        finish = resolve;
      }),
  );
  render(() => (
    <Composer
      cancelReply={() => {}}
      person={() => undefined}
      channelId="c"
      channelName="backend"
      busy={false}
      onError={() => {}}
      send={send}
    />
  ));
  const input = screen.getByLabelText("Write a message") as HTMLTextAreaElement;
  fireEvent.input(input, { target: { value: "first message" } });
  fireEvent.submit(input.closest("form")!);
  fireEvent.submit(input.closest("form")!);
  expect(send).toHaveBeenCalledTimes(1);
  fireEvent.input(input, { target: { value: "new draft" } });
  finish(true);
  await waitFor(() => expect(input.value).toBe("new draft"));
});
it("completes a mention with the keyboard without losing surrounding text", () => {
  render(() => (
    <Composer
      cancelReply={() => {}}
      person={() => undefined}
      channelId="c"
      channelName="backend"
      busy={false}
      onError={() => {}}
      send={async () => true}
      participants={[
        {
          id: "p",
          name: "Alice Martin",
          handle: "alice",
          role: "member",
          presence: "online",
          last_seen: "",
        },
      ]}
    />
  ));
  const input = screen.getByLabelText("Write a message") as HTMLTextAreaElement;
  fireEvent.input(input, { target: { value: "Hello @ali" } });
  expect(screen.getByRole("option", { name: /Alice Martin/ })).toBeTruthy();
  fireEvent.keyDown(input, { key: "Enter" });
  expect(input.value).toBe("Hello @alice ");
});
it("offers group mentions from the button and lets users select them", () => {
  render(() => (
    <Composer
      cancelReply={() => {}}
      person={() => undefined}
      channelId="c"
      channelName="backend"
      busy={false}
      onError={() => {}}
      send={async () => true}
    />
  ));
  fireEvent.click(screen.getByRole("button", { name: "Insert a mention" }));
  expect(screen.getByRole("option", { name: /@here/ })).toBeTruthy();
  fireEvent.click(screen.getByRole("option", { name: /@channel/ }));
  expect(
    (screen.getByLabelText("Write a message") as HTMLTextAreaElement).value,
  ).toBe("@channel ");
});
it("navigates suggestions and closes the list with Escape", () => {
  render(() => (
    <Composer
      cancelReply={() => {}}
      person={() => undefined}
      channelId="c"
      channelName="backend"
      busy={false}
      onError={() => {}}
      send={async () => true}
    />
  ));
  fireEvent.click(screen.getByRole("button", { name: "Insert a mention" }));
  const input = screen.getByLabelText("Write a message");
  fireEvent.keyDown(input, { key: "ArrowDown" });
  expect(
    screen
      .getByRole("option", { name: /@channel/ })
      .getAttribute("aria-selected"),
  ).toBe("true");
  fireEvent.keyDown(input, { key: "Escape" });
  expect(screen.queryByRole("listbox")).toBeNull();
});

it("keeps the selected mention tied to the same person when the roster changes", () => {
  const person = (handle: string) => ({
    id: handle,
    name: handle,
    handle,
    role: "member",
    presence: "online",
    last_seen: "",
  });
  const [roster, update] = createSignal([person("alice"), person("bruno")]);
  render(() => (
    <Composer
      cancelReply={() => {}}
      person={() => undefined}
      channelId="c"
      channelName="backend"
      busy={false}
      onError={() => {}}
      send={async () => true}
      participants={roster()}
    />
  ));
  fireEvent.click(screen.getByRole("button", { name: "Insert a mention" }));
  const input = screen.getByLabelText("Write a message") as HTMLTextAreaElement;
  for (let i = 0; i < 3; i++) fireEvent.keyDown(input, { key: "ArrowDown" });
  expect(
    screen
      .getByRole("option", { name: /@bruno/ })
      .getAttribute("aria-selected"),
  ).toBe("true");
  update([person("alice"), person("avery"), person("bruno")]);
  flush();
  fireEvent.keyDown(input, { key: "Enter" });
  expect(input.value).toBe("@bruno ");
});

it("ranks listeners first unless a handle matches exactly and updates on disconnect", () => {
  const agent = (handle: string, presence: string) => ({
    id: handle,
    name: handle,
    handle,
    role: "agent",
    owner_id: "alice",
    presence,
    last_seen: "",
  });
  const [listeners, setListeners] = createSignal(new Set(["codex-2"]));
  render(() => (
    <Composer
      cancelReply={() => {}}
      person={() => undefined}
      channelId="c"
      channelName="backend"
      busy={false}
      onError={() => {}}
      send={async () => true}
      participants={[
        agent("codex", "offline"),
        agent("codex-1", "online"),
        agent("codex-2", "offline"),
      ]}
      listening={listeners()}
    />
  ));
  const input = screen.getByLabelText("Write a message");
  fireEvent.input(input, { target: { value: "@cod" } });
  expect(screen.getAllByRole("option")[0].textContent).toMatch(
    /@codex-2.*Listening/,
  );
  expect(screen.getByRole("option", { name: /@codex-1.*Online/ })).toBeTruthy();
  fireEvent.input(input, { target: { value: "@codex" } });
  expect(screen.getAllByRole("option")[0].textContent).toMatch(
    /@codex.*Offline/,
  );
  setListeners(new Set<string>());
  flush();
  expect(screen.queryByText("Listening")).toBeNull();
  expect(
    screen.getByRole("option", { name: /@codex-2.*Offline/ }),
  ).toBeTruthy();
});
