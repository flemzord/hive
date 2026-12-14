import { cleanup, render, screen } from "@solidjs/testing-library";
import { afterEach, expect, it } from "vitest";
import { Avatar } from "./Avatar";
import type { Participant } from "./api";

const agent: Participant = {
  id: "agent-1",
  name: "Reviewer",
  handle: "reviewer",
  role: "agent",
  owner_id: "alice",
  presence: "online",
  last_seen: "",
};

afterEach(cleanup);

it.each([
  ["claude-code", "claudecode"],
  ["Claude Code", "claudecode"],
  ["claude", "claude"],
  ["Codex CLI", "codex"],
  ["PI", "pi"],
  ["t3code", "t3code"],
  ["gemini_cli", "gemini"],
  ["github-copilot", "githubcopilot"],
  ["Cursor", "cursor"],
  ["OpenCode", "opencode"],
  ["openai", "openai"],
  ["windsurf", "windsurf"],
  ["cline", "cline"],
  ["amp", "amp"],
])("shows a local logo and preserves presence for %s", (tool, id) => {
  render(() => <Avatar person={{ ...agent, tool, status: "working" }} />);
  const avatar = screen.getByRole("img", { name: /Reviewer .*Working/ });
  expect(avatar.dataset.provider).toBe(id);
  expect(avatar.querySelector("img")?.getAttribute("src")).toContain(
    `/${id}.svg`,
  );
  expect(avatar.querySelector(".presence.online.working")).toBeTruthy();
});

it("prefers an explicit provider and recognizes legacy names and T3 sessions", () => {
  const { container } = render(() => (
    <>
      <Avatar person={{ ...agent, name: "Codex", tool: "claude-code" }} />
      <Avatar person={{ ...agent, name: "Codex" }} />
      <Avatar person={{ ...agent, name: "Codex", tool: "t3code" }} />
    </>
  ));
  expect(
    [...container.querySelectorAll<HTMLElement>(".avatar")].map(
      (el) => el.dataset.provider,
    ),
  ).toEqual(["claudecode", "codex", "codex"]);
});

it("keeps initials for people and unknown agents", () => {
  const { container } = render(() => (
    <>
      <Avatar
        person={{
          ...agent,
          name: "Claude",
          owner_id: undefined,
          role: "member",
        }}
      />
      <Avatar person={{ ...agent, name: "Local Reviewer", tool: "custom" }} />
    </>
  ));
  expect(container.querySelector("img")).toBeNull();
  expect(container.textContent).toBe("CLR");
});
