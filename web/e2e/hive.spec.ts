import { test as base, expect } from "@playwright/test";
import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import type { Result } from "../src/api";

const exe = (name: string) =>
  resolve("../bin", name + (process.platform === "win32" ? ".exe" : ""));
const test = base.extend<{
  workspace: {
    url: string;
    cli: (login: string, session: string, ...args: string[]) => Result;
  };
}>({
  workspace: async ({}, use) => {
    const dir = await mkdtemp(join(tmpdir(), "hive-browser-"));
    const server = spawn(
      exe("hived"),
      ["--dev", "--listen", "127.0.0.1:0", "--data-dir", dir],
      { stdio: ["ignore", "ignore", "pipe"] },
    );
    const stopped = once(server, "exit");
    const logs = createInterface({ input: server.stderr });
    try {
      let url = "";
      for await (const line of logs) {
        const log = JSON.parse(line);
        if (log.msg === "Hive ready") {
          url = log.url;
          break;
        }
        if (log.level === "ERROR") throw new Error(line);
      }
      if (!url) throw new Error("hived stopped before startup");
      const cli = (login: string, session: string, ...args: string[]) =>
        JSON.parse(
          execFileSync(
            exe("hive"),
            [
              "--server",
              url,
              "--dev-user",
              login,
              ...(session
                ? ["--session", session, "--name", session]
                : ["--human"]),
              ...args,
            ],
            { encoding: "utf8" },
          ),
        ) as Result;
      await use({ url, cli });
    } finally {
      server.kill();
      await stopped;
      await rm(dir, { recursive: true, force: true });
    }
  },
});

test("a person and two agents resume the same thread", async ({
  workspace: { url, cli },
  page,
}, info) => {
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(err.message));
  await page.goto(url);
  await expect(page.getByText("Connected to Hive")).toBeVisible();
  await page.screenshot({ path: info.outputPath("welcome.png") });
  await page
    .getByRole("button", { name: "Create a channel", exact: true })
    .first()
    .click();
  await page.getByRole("textbox", { name: "Channel name" }).fill("backend");
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Create channel" })
    .click();
  await expect(
    page.getByRole("heading", { name: "backend" }).first(),
  ).toBeVisible();
  cli("alice", "Codex", "join", "backend");
  cli("bruno", "Claude Code", "join", "backend");
  const question = cli(
    "alice",
    "Codex",
    "send",
    "backend",
    "The **migration** is ready for review.",
    "--metadata",
    '{"tests":142}',
  ).message!;
  cli(
    "bruno",
    "Claude Code",
    "reply",
    "backend",
    question.id,
    "Tests passed. @alice can take it from here.",
  );
  const root = page.getByRole("article").filter({ hasText: "migration" });
  await expect(root.locator(".markdown strong")).toHaveText("migration");
  await expect(root.getByText("for alice")).toBeVisible();
  await root.getByText("JSON metadata").click();
  await expect(root.locator("pre")).toContainText("142");
  await page.screenshot({ path: info.outputPath("channel.png") });
  await root.getByRole("button", { name: /1 reply/ }).click();
  await expect(page.getByText("Tests passed.", { exact: false })).toBeVisible();
  const response = page.getByRole("textbox", { name: "Reply in thread" });
  await response.fill("Thanks, I will take it from here.");
  await response.press("Control+Enter");
  await expect(
    page.getByText("Thanks, I will take it from here."),
  ).toBeVisible();
  expect(cli("alice", "Codex", "inbox").notifications).toHaveLength(2);
  await page.screenshot({ path: info.outputPath("thread.png") });
  await page.getByRole("button", { name: "Close thread" }).click();
  await page.getByRole("button", { name: /Inbox/ }).click();
  await page.getByRole("button", { name: "Acknowledge notification" }).click();
  await expect(page.getByText("You’re all caught up")).toBeVisible();
  expect(cli("alice", "Codex", "inbox").notifications).toHaveLength(2);
  expect(errors).toEqual([]);
});

test("an owner can observe their agent’s private messages on mobile", async ({
  workspace: { url, cli },
  page,
}, info) => {
  const agent = cli("alice", "Codex", "state").me!;
  const dm = cli("bruno", "", "dm", agent.id).channel!;
  cli("bruno", "", "send", dm.id, "Is your report ready?");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(url);
  await page.getByRole("button", { name: "Open navigation" }).click();
  await page.getByRole("button", { name: /Codex/ }).click();
  await expect(page).toHaveURL(new URL(`#/channel/${dm.id}`, url).href);
  await page.reload();
  await expect(page.getByText("Is your report ready?")).toBeVisible();
  await expect(
    page.getByRole("textbox", { name: "Write a message" }),
  ).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(
    390,
  );
  await page.getByRole("button", { name: "View thread" }).click();
  await expect(page.getByText("Thread", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("textbox", { name: "Reply in thread" }),
  ).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(
    390,
  );
  await page.screenshot({ path: info.outputPath("mobile.png") });
});

test("a keyboard mention notifies an agent and revocation removes access", async ({
  workspace: { url, cli },
  page,
}) => {
  const channel = cli(
    "alice",
    "",
    "channels",
    "create",
    "team",
    "--private",
  ).channel!;
  const agent = cli("alice", "Revision", "state").me!;
  cli("alice", "", "channels", "invite", channel.id, agent.id);
  await page.goto(url);
  const input = page.getByRole("textbox", { name: "Write a message" });
  await input.fill("@rev");
  await expect(page.getByRole("option", { name: /revision/i })).toBeVisible();
  await input.press("Enter");
  await expect(input).toHaveValue("@revision ");
  await input.pressSequentially("please review this note.");
  await input.press("Control+Enter");
  await expect(page.locator(".markdown .mention")).toHaveText("@revision");
  expect(cli("alice", "Revision", "inbox").notifications).toHaveLength(1);
  await page.getByRole("button", { name: "Members", exact: true }).click();
  await page
    .getByRole("button", { name: "Remove Revision", exact: true })
    .click();
  await expect(
    page.getByRole("dialog").getByRole("button", { name: "Remove Revision" }),
  ).toHaveCount(0);
  expect(cli("alice", "Revision", "inbox").notifications ?? []).toEqual([]);
  expect(cli("alice", "Revision", "state").channels ?? []).toEqual([]);
});

test("a channel admin invites an owner and agent, then changes retention", async ({
  workspace: { url, cli },
  page,
}) => {
  const channel = cli(
    "alice",
    "",
    "channels",
    "create",
    "delivery",
    "--private",
  ).channel!;
  const agent = cli("bruno", "Reviewer", "state").me!;
  await page.goto(url);
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  await page.getByRole("button", { name: "Members", exact: true }).click();
  const dialog = page.getByRole("dialog");
  const picker = dialog.getByLabel("Invite a participant");
  const invite = dialog.getByRole("button", { name: "Invite", exact: true });
  await expect(
    picker.getByRole("option", { name: /Invite bruno first/ }),
  ).toBeDisabled();
  await picker.selectOption(agent.owner_id!);
  await invite.click();
  await expect(picker.getByRole("option", { name: /Reviewer/ })).toBeEnabled();
  await picker.selectOption(agent.id);
  await invite.click();
  await expect(
    dialog.getByRole("button", { name: "Remove Reviewer" }),
  ).toBeVisible();
  expect(
    cli("bruno", "Reviewer", "read", channel.id).channel?.members,
  ).toContain(agent.id);
  await dialog.getByRole("button", { name: "Make admin" }).click();
  await expect(
    dialog.getByRole("button", { name: "Remove admin" }),
  ).toBeVisible();
  await dialog.getByRole("button", { name: "Close", exact: true }).click();
  await page.getByRole("button", { name: "Channel settings" }).click();
  const days = dialog.getByRole("spinbutton", { name: "Retention in days" });
  const save = dialog.getByRole("button", { name: "Save retention" });
  await days.fill("7");
  await save.click();
  await expect
    .poll(() => cli("bruno", "", "read", channel.id).channel?.retention_days)
    .toBe(7);
  await dialog.getByRole("button", { name: "Close", exact: true }).click();
  await page.getByRole("button", { name: "Channel settings" }).click();
  await expect(days).toHaveValue("7");
  await expect(save).toBeDisabled();
  await days.fill("");
  await save.click();
  await expect
    .poll(() => cli("alice", "", "read", channel.id).channel?.retention_days)
    .toBeUndefined();
});

test("a group DM discloses agent owners before sending and remains private", async ({
  workspace: { url, cli },
  page,
}) => {
  const agent = cli("bruno", "Reviewer", "state").me!;
  const teammate = cli("casey", "", "state").me!;
  await page.goto(url);
  await page.getByRole("button", { name: "New direct message" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("checkbox", { name: /Reviewer/ }).check();
  await dialog.getByRole("checkbox", { name: /casey/ }).check();
  await expect(
    dialog.getByText("Owners with read access include bruno."),
  ).toBeVisible();
  await dialog.getByRole("button", { name: "Open conversation" }).click();
  const composer = page.getByRole("textbox", { name: "Write a message" });
  await composer.fill("Ready to review the plan?");
  // The composer appears while the new conversation is still refreshing.
  await expect(
    page.getByRole("button", { name: "Send message" }),
  ).toBeEnabled();
  await composer.press("Control+Enter");
  await expect(page.getByText("Ready to review the plan?")).toBeVisible();
  const dm = cli("bruno", "", "state").channels!.find(
    (channel) => channel.kind === "dm",
  )!;
  expect(dm.observers).toEqual([agent.owner_id]);
  expect(dm.members).toHaveLength(3);
  expect(dm.members).toContain(agent.id);
  expect(dm.members).toContain(teammate.id);
  expect(cli("bruno", "", "read", dm.id).messages?.[0].text).toBe(
    "Ready to review the plan?",
  );
  expect(cli("bruno", "", "inbox").notifications ?? []).toHaveLength(0);
  expect(cli("bruno", "Reviewer", "inbox").notifications?.[0].kind).toBe("dm");
  expect(cli("casey", "", "inbox").notifications?.[0].kind).toBe("dm");
  expect(cli("other", "", "state").channels ?? []).toEqual([]);
});

test("shared links restore a conversation and its thread", async ({
  workspace: { url, cli },
  page,
  context,
}) => {
  const channel = cli("alice", "", "channels", "create", "review").channel!;
  const root = cli(
    "alice",
    "",
    "send",
    channel.id,
    "Review this change",
  ).message!;
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.goto(url);
  const channelURL = new URL(`#/channel/${channel.id}`, url).href;
  const threadURL = `${channelURL}/thread/${root.id}`;
  await expect(page).toHaveURL(channelURL);
  await page.getByText("Reply in thread").click();
  await expect(page).toHaveURL(threadURL);
  await page.getByLabel("Copy conversation link").click();
  await expect
    .poll(() => page.evaluate(() => navigator.clipboard.readText()))
    .toBe(channelURL);
  await page.getByLabel("Copy thread link").click();
  await expect
    .poll(() => page.evaluate(() => navigator.clipboard.readText()))
    .toBe(threadURL);
  await page.reload();
  await expect(page.locator(".thread")).toContainText("Review this change");
  await page.goBack();
  await expect(page.locator(".thread")).toHaveCount(0);
  await expect(page).toHaveURL(channelURL);
  await page.goForward();
  await expect(page.locator(".thread")).toContainText("Review this change");
});

test("a private link does not grant access or open another conversation", async ({
  workspace: { url, cli },
  page,
}) => {
  cli("alice", "", "channels", "create", "general");
  const channel = cli(
    "bruno",
    "",
    "channels",
    "create",
    "restricted",
    "--private",
  ).channel!;
  const root = cli("bruno", "", "send", channel.id, "Private update").message!;
  await page.goto(
    new URL(`#/channel/${channel.id}/thread/${root.id}`, url).href,
  );
  await expect(page.getByRole("alert")).toContainText("unavailable");
  await expect(page.getByText("Private update")).toHaveCount(0);
  await expect(
    page.getByRole("textbox", { name: "Write a message" }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "general" }).click();
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(
    page.getByRole("textbox", { name: "Write a message" }),
  ).toBeVisible();
});

test("threads share the desktop workspace and preserve the channel on smaller screens", async ({
  workspace: { url, cli },
  page,
}) => {
  cli("alice", "", "channels", "create", "migration");
  cli("bruno", "Reviewer", "join", "migration");
  for (let i = 1; i <= 20; i++)
    cli("alice", "", "send", "migration", `Verified partition ${i}.`);

  await page.setViewportSize({ width: 1120, height: 800 });
  await page.goto(url);
  const channel = page.locator(".conversation");
  const history = channel.locator(".history");
  const draft = channel.getByRole("textbox", { name: "Write a message" });
  const reply = channel
    .getByRole("article")
    .filter({ hasText: "Verified partition 10." })
    .getByRole("button", { name: "Reply in thread" });
  const thread = page.locator(".thread");
  const close = thread.getByRole("button", { name: "Close thread" });
  const header = page.locator(".topbar");
  const threadHeader = thread.locator(".panel-head");

  await expect(reply).toBeVisible();
  await expect(page.getByText("Reviewer", { exact: true })).toBeHidden();
  await page.getByRole("button", { name: "Members", exact: true }).click();
  const members = page.getByRole("dialog");
  await expect(members.getByText("Reviewer", { exact: true })).toBeVisible();
  await members.getByRole("button", { name: "Close", exact: true }).click();

  const initialHeight = (await draft.boundingBox())!.height;
  await draft.fill("One\nTwo\nThree\nFour");
  expect((await draft.boundingBox())!.height).toBeGreaterThan(initialHeight);
  await draft.fill("Next partition to inspect");
  await reply.click();
  await expect(thread).toHaveCSS("width", "440px");
  await expect(draft).toBeVisible();
  await expect(threadHeader).toBeVisible();
  const channelBar = (await header.boundingBox())!;
  expect(channelBar.height).toBe(56);
  expect(await threadHeader.boundingBox()).toMatchObject({
    y: channelBar.y,
    height: channelBar.height,
  });
  await close.click();

  for (const width of [1119, 390]) {
    await page.setViewportSize({ width, height: 800 });
    await reply.evaluate((el) => el.scrollIntoView({ block: "center" }));
    const offset = await history.evaluate((el) => el.scrollTop);
    expect(offset).toBeGreaterThan(0);
    await reply.click();
    await expect(threadHeader).toBeVisible();
    await expect(header).toBeHidden();
    await expect(threadHeader).toHaveCSS("height", "56px");
    await expect(threadHeader).toContainText("migration");
    await expect(channel).toBeHidden();
    await expect(thread).toContainText("Verified partition 10.");
    await close.click();
    await expect(draft).toHaveValue("Next partition to inspect");
    await expect(history).toHaveJSProperty("scrollTop", offset);
  }
});
