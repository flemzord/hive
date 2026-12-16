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

test("a person and two agents exchange quoted replies in one channel", async ({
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
  const answer = cli(
    "bruno",
    "Claude Code",
    "reply",
    "backend",
    question.id,
    "Tests passed. @alice can take it from here.",
  ).message!;
  const root = page
    .getByRole("article")
    .filter({ has: page.locator(".markdown strong") });
  await expect(root.locator(".markdown strong")).toHaveText("migration");
  await expect(root.getByText("for alice")).toBeVisible();
  await root.getByText("JSON metadata").click();
  await expect(root.locator("pre")).toContainText("142");
  await page.screenshot({ path: info.outputPath("channel.png") });
  const second = page.getByRole("article").nth(1);
  await expect(second.locator(".quote strong")).toHaveText("Codex");
  await expect(second.locator(".quote")).toContainText("migration");
  await second.hover();
  await second.getByRole("button", { name: "Reply" }).click();
  const response = page.getByRole("textbox", { name: "Write a reply" });
  await expect(response).toBeFocused();
  await response.fill("Thanks, I will take it from here.");
  await response.press("Control+Enter");
  await expect(
    page.getByText("Thanks, I will take it from here."),
  ).toBeVisible();
  expect(cli("alice", "Codex", "inbox").notifications).toHaveLength(1);
  await expect
    .poll(() => cli("alice", "", "inbox").notifications ?? [])
    .toEqual([]);
  expect(cli("alice", "", "read", "backend").messages?.at(-1)?.reply_to).toBe(
    answer.id,
  );
  await expect(
    page.getByRole("article").nth(2).locator(".quote"),
  ).toContainText("Tests passed");
  await page.screenshot({ path: info.outputPath("replies.png") });
  await page.getByRole("button", { name: /Inbox/ }).click();

  await expect(page.getByText("You’re all caught up")).toBeVisible();
  expect(cli("alice", "Codex", "inbox").notifications).toHaveLength(1);
  expect(errors).toEqual([]);
});

test("a nonmember can read public replies on mobile", async ({
  workspace: { url, cli },
  page,
}, info) => {
  const channel = cli("bruno", "", "channels", "create", "updates").channel!;
  const source = cli(
    "bruno",
    "",
    "send",
    channel.id,
    "Is your report ready?",
  ).message!;
  cli("bruno", "", "reply", channel.id, source.id, "Yes, sending it now.");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(url);
  await page.getByRole("button", { name: "Open navigation" }).click();
  await page.getByRole("button", { name: /updates/ }).click();
  await expect(page).toHaveURL(new URL(`#/channel/${channel.id}`, url).href);
  await page.reload();
  await expect(
    page.locator(".markdown").getByText("Is your report ready?"),
  ).toBeVisible();
  await expect(
    page.getByRole("textbox", { name: "Write a message" }),
  ).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(
    390,
  );
  await expect(page.locator(".quote")).toContainText("Is your report ready?");
  await expect(page.getByRole("button", { name: "Reply" })).toHaveCount(0);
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

test("shared links restore a channel and a specific message", async ({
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
  const messageURL = `${channelURL}/message/${root.id}`;
  await expect(page).toHaveURL(channelURL);
  await page.getByLabel("Copy conversation link").click();
  await expect
    .poll(() => page.evaluate(() => navigator.clipboard.readText()))
    .toBe(channelURL);
  await page.getByRole("article").hover();
  await page.getByLabel("Copy message link").click();
  await expect
    .poll(() => page.evaluate(() => navigator.clipboard.readText()))
    .toBe(messageURL);
  await page.goto(messageURL);
  await page.reload();
  await expect(page.locator(".active-message")).toContainText(
    "Review this change",
  );
  await page.goBack();
  await expect(page.locator(".active-message")).toHaveCount(0);
  await expect(page).toHaveURL(channelURL);
  await page.goForward();
  await expect(page.locator(".active-message")).toContainText(
    "Review this change",
  );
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
    new URL(`#/channel/${channel.id}/message/${root.id}`, url).href,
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

test("message actions work with hover, keyboard and narrow screens without shifting messages", async ({
  workspace: { url, cli },
  page,
}) => {
  cli("alice", "", "channels", "create", "incident");
  cli("alice", "", "send", "incident", "Check latency");
  cli("alice", "", "send", "incident", "Back to normal");
  await page.goto(url);
  const rows = page.getByRole("article");
  const actions = rows.first().locator(".message-actions");
  await expect(actions).toHaveCSS("opacity", "0");
  const position = await rows.last().boundingBox();
  await rows.first().hover();
  await expect(actions).toHaveCSS("opacity", "1");
  await expect(rows.last().boundingBox()).resolves.toEqual(position);
  await page.mouse.move(0, 0);
  await expect(actions).toHaveCSS("opacity", "0");
  await rows.first().locator("summary").first().focus();
  await page.keyboard.press("Tab");
  await expect(actions.getByRole("button", { name: "Reply" })).toBeFocused();
  await expect(actions).toHaveCSS("opacity", "1");
  await page.keyboard.press("Enter");
  await expect(page.getByLabel("Write a reply")).toBeFocused();
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(rows.last().locator(".message-actions")).toHaveCSS(
    "opacity",
    "1",
  );
  expect(
    await page
      .locator(".topbar p")
      .evaluate((el) => el.scrollWidth <= el.clientWidth),
  ).toBe(true);
});

test("reply previews preserve the draft and scroll position across screen sizes", async ({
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
  const row = channel
    .getByRole("article")
    .filter({ hasText: "Verified partition 10." });
  const reply = row.getByRole("button", { name: "Reply" });
  const close = page.getByLabel("Cancel reply");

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
  for (const width of [1120, 1119, 390]) {
    await page.setViewportSize({ width, height: 800 });
    await reply.evaluate((el) => el.scrollIntoView({ block: "center" }));
    const offset = await history.evaluate((el) => el.scrollTop);
    expect(offset).toBeGreaterThan(0);
    await row.hover();
    await reply.click();
    await expect(page.getByLabel("Write a reply")).toHaveValue(
      "Next partition to inspect",
    );
    await expect(page.locator(".reply-preview")).toContainText(
      "Verified partition 10.",
    );
    await expect(history).toBeVisible();
    await close.click();
    await expect(draft).toHaveValue("Next partition to inspect");
    await expect(history).toHaveJSProperty("scrollTop", offset);
  }
});

test("visible messages sync across tabs including replies without clearing another channel", async ({
  workspace: { url, cli },
  page,
  context,
}) => {
  const team = cli("alice", "", "channels", "create", "team").channel!;
  const other = cli("alice", "", "channels", "create", "other").channel!;
  for (const c of [team, other]) cli("bruno", "", "join", c.id);
  const root = cli(
    "bruno",
    "",
    "send",
    team.id,
    "@alice please review",
  ).message!;
  cli("bruno", "", "reply", team.id, root.id, "@alice reply here");
  cli("bruno", "", "send", other.id, "@alice separate channel");
  const inbox = await context.newPage();
  await inbox.goto(new URL("#/inbox", url).href);
  await expect(inbox.getByText(/please review/)).toBeVisible();
  await expect(
    inbox.locator(".channel-button").filter({ hasText: "team" }).locator("b"),
  ).toHaveText("2");
  await page.goto(new URL(`#/channel/${team.id}`, url).href);
  await expect(
    page.locator(".markdown").getByText(/please review/),
  ).toBeVisible();
  await expect(inbox.getByText(/please review/)).toHaveCount(0);
  await expect(
    inbox.locator(".channel-button").filter({ hasText: "team" }).locator("b"),
  ).toHaveCount(0);
  await expect(page.getByText(/reply here/)).toBeVisible();
  await expect(inbox.getByText(/reply here/)).toHaveCount(0);
  await expect(inbox.getByText(/separate channel/)).toBeVisible();
  expect(
    cli("alice", "", "inbox").notifications?.map((n) => n.message.channel_id),
  ).toEqual([other.id]);
  await page.reload();
  await expect(page.getByText(/reply here/)).toBeVisible();
  await expect(page.locator(".channel-button.active b")).toHaveCount(0);
  await inbox.getByRole("button", { name: "Acknowledge notification" }).click();
  await expect(inbox.getByText("You’re all caught up")).toBeVisible();
});

test("a hidden tab and a scrolled-up channel leave incoming messages pending", async ({
  workspace: { url, cli },
  page,
}) => {
  const team = cli("alice", "", "channels", "create", "team").channel!;
  cli("bruno", "", "join", team.id);
  cli("bruno", "", "send", team.id, "@alice first");
  await page.addInitScript(() =>
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      value: "hidden",
    }),
  );
  await page.goto(new URL(`#/channel/${team.id}`, url).href);
  await expect(page.getByText(/first/)).toBeVisible();
  await page.evaluate(
    () =>
      new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      ),
  );
  expect(cli("alice", "", "inbox").notifications).toHaveLength(1);
  await page.evaluate(() => {
    Reflect.deleteProperty(document, "visibilityState");
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await expect
    .poll(() => cli("alice", "", "inbox").notifications ?? [])
    .toEqual([]);
  cli("bruno", "", "send", team.id, "long message\n\n" + "line\n\n".repeat(90));
  const history = page.locator(".conversation .history");
  await expect(history.getByText(/long message/)).toBeAttached();
  await expect
    .poll(() => cli("alice", "", "read", team.id).channel?.unread)
    .toBe(0);
  await history.evaluate((el) => (el.scrollTop = 0));
  cli("bruno", "", "send", team.id, "@alice newest");
  await expect(page.getByText(/newest/)).toBeAttached();
  await expect(page.getByText(/newest/)).not.toBeInViewport();
  await expect(page.locator(".channel-button.active b")).toHaveText("1");
  expect(cli("alice", "", "inbox").notifications).toHaveLength(1);
  await history.evaluate((el) => (el.scrollTop = el.scrollHeight));
  await expect
    .poll(() => cli("alice", "", "inbox").notifications ?? [])
    .toEqual([]);
  await expect(page.locator(".channel-button.active b")).toHaveCount(0);
});

test("marking a channel read clears its replies but keeps the agent inbox", async ({
  workspace: { url, cli },
  page,
}) => {
  const team = cli("alice", "", "channels", "create", "team").channel!;
  cli("bruno", "", "join", team.id);
  cli("alice", "review", "join", team.id);
  const root = cli("bruno", "", "send", team.id, "Review").message!;
  cli("bruno", "", "reply", team.id, root.id, "@alice @review verify");
  await page.goto(new URL(`#/channel/${team.id}`, url).href);
  await page.getByRole("button", { name: "Channel settings" }).click();
  await page.getByRole("button", { name: "Mark channel as read" }).click();
  await expect
    .poll(() => cli("alice", "", "inbox").notifications ?? [])
    .toEqual([]);
  expect(cli("alice", "review", "inbox").notifications).toHaveLength(1);
});

test("mention listeners appear and disappear without a page reload", async ({
  workspace: { url, cli },
  page,
}) => {
  cli("alice", "", "channels", "create", "support");
  cli("bruno", "Reviewer", "join", "support");
  await page.goto(url);
  await page.getByRole("button", { name: "Members", exact: true }).click();
  const members = page.getByRole("dialog");
  await expect(members.getByText("Reviewer", { exact: true })).toBeVisible();
  const badge = members.getByText("Listening", { exact: true });
  await expect(badge).toHaveCount(0);
  const listener = spawn(exe("hive"), [
    "--server",
    url,
    "--dev-user",
    "bruno",
    "--session",
    "Reviewer",
    "--name",
    "Reviewer",
    "events",
    "--follow",
  ]);
  const stopped = once(listener, "exit");
  try {
    await expect(badge).toBeVisible();
    await expect(page.locator(".topbar")).toContainText("1 listening");
  } finally {
    listener.kill();
    await stopped;
  }
  await expect(badge).toHaveCount(0);
  await expect(members.getByText("Reviewer", { exact: true })).toBeVisible();
});

test("labels follow channel links, retain history and keep hidden notifications unread", async ({
  workspace: { url, cli },
  page,
}) => {
  const ch = cli("alice", "", "channels", "create", "triage").channel!;
  cli("bruno", "", "join", ch.id);
  await page.goto(new URL(`#/channel/${ch.id}`, url).href);
  await page.getByLabel("Write a message").fill("Reproduce timeout");
  await page.getByLabel("Add message label").click();
  await page.getByLabel("Label key 1").fill("status");
  await page.getByLabel("Label value 1").fill("open");
  await page.getByLabel("Send message").click();
  const root = page
    .getByRole("article")
    .filter({ hasText: "Reproduce timeout" });
  await root.getByTitle("Filter by status=open").click();
  await expect(page.getByText("Clear filters")).toBeVisible();
  const shared = page.url();
  await page.reload();
  await expect(root).toBeVisible();
  cli("bruno", "", "send", ch.id, "@alice unrelated");
  cli("bruno", "", "send", ch.id, "@alice matching", "--label", "status=open");
  await expect(page.getByText(/matching/)).toBeVisible();
  await expect(page.getByText(/unrelated/)).toHaveCount(0);
  await expect
    .poll(() =>
      cli("alice", "", "inbox").notifications?.map((n) => n.message.text),
    )
    .toEqual(["@alice unrelated"]);
  expect(cli("alice", "", "read", ch.id).channel?.unread).toBe(2);
  await root.hover();
  await root.getByText("Reply").click();
  await expect(page.locator(".reply-preview")).toBeVisible();
  await page.getByLabel("Cancel reply").click();
  await expect(page).toHaveURL(shared);
  await root.hover();
  await root.getByRole("button", { name: "Labels" }).click();
  await page.getByLabel("Label value 1").fill("done");
  await page.getByRole("button", { name: "Save labels" }).click();
  await expect(root).toHaveCount(0);
  await page.getByText("Clear filters").click();
  await root.hover();
  await root.getByRole("button", { name: "Labels" }).click();
  await page.getByText("Label history").click();
  await expect(page.getByRole("dialog")).toContainText("open → done");
  await page.getByLabel("Remove label 1").click();
  await page.getByRole("button", { name: "Save labels" }).click();
  await expect(root.locator(".label-chip")).toHaveCount(0);
});

test("label watches show their filters and emit only a matching message", async ({
  workspace: { url, cli },
  page,
}) => {
  cli("alice", "", "channels", "create", "bugs");
  cli("bruno", "Reviewer", "join", "bugs");
  await page.goto(url);
  await page.getByRole("button", { name: "Members", exact: true }).click();
  const members = page.getByRole("dialog");
  const listener = spawn(exe("hive"), [
    "--server",
    url,
    "--dev-user",
    "bruno",
    "--session",
    "Reviewer",
    "--name",
    "Reviewer",
    "events",
    "--follow",
    "--channel",
    "#bugs",
    "--label",
    "type=bug",
    "--label",
    "status=open",
    "--max-events",
    "1",
  ]);
  const stopped = once(listener, "exit");
  let output = "";
  listener.stdout.on("data", (chunk) => (output += chunk));
  try {
    await expect(members.getByText("Watching labels")).toBeVisible();
    await expect(members.getByText("type=bug")).toBeVisible();
    await expect(members.getByText("status=open")).toBeVisible();
    await expect(members.getByText("Listening", { exact: true })).toHaveCount(
      0,
    );
    cli(
      "alice",
      "",
      "send",
      "bugs",
      "Unrelated task",
      "--label",
      "type=task",
      "--label",
      "status=open",
    );
    const root = cli(
      "alice",
      "",
      "send",
      "bugs",
      "New bug",
      "--label",
      "type=bug",
    ).message!;
    cli("alice", "", "label", "bugs", root.id, "status=open");
    await expect.poll(() => output).toContain("hive.label_match");
    expect(JSON.parse(output)).toMatchObject({
      event: "hive.label_match",
      message_id: root.id,
      channel_id: root.channel_id,
    });
    await expect(members.getByText("Watching labels")).toHaveCount(0);
  } finally {
    listener.kill();
    await stopped;
  }
});

test("follows system color changes without losing the quote or draft", async ({
  workspace: { url, cli },
  page,
}, info) => {
  cli("alice", "", "channels", "create", "backend");
  cli("alice", "Codex", "join", "backend");
  const root = cli(
    "alice",
    "Codex",
    "send",
    "backend",
    "Review the `migration` before deploying.",
    "--label",
    "status=review",
  ).message!;
  cli("alice", "", "reply", "backend", root.id, "Thanks @codex, checking now.");
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto(url);
  await page.getByRole("article").first().hover();
  await page.getByRole("button", { name: "Reply" }).first().click();
  const draft = page.getByRole("textbox", { name: "Write a reply" });
  await draft.fill("The migration is ready.");
  const channel = page.locator(".conversation");
  await expect(channel).toHaveCSS("background-color", "rgb(28, 32, 42)");
  await page.screenshot({ path: info.outputPath("dark-reply.png") });
  await page.emulateMedia({ colorScheme: "light" });
  await expect(channel).toHaveCSS("background-color", "rgb(255, 255, 255)");
  await page.emulateMedia({ colorScheme: "dark" });
  await expect(channel).toHaveCSS("background-color", "rgb(28, 32, 42)");
  await expect(draft).toHaveValue("The migration is ready.");
  await expect(page.locator(".reply-preview")).toContainText("migration");
  await page.getByLabel("Cancel reply").click();
  await page.getByRole("button", { name: "Members", exact: true }).click();
  await expect(page.getByRole("dialog")).toHaveCSS(
    "background-color",
    "rgb(37, 43, 56)",
  );
});

test("theme shortcuts and settings stay in sync across reloads and tabs", async ({
  workspace: { url },
  page,
}, info) => {
  await page.emulateMedia({ colorScheme: "light" });
  await page.goto(url + "/#/settings");
  const shortcut = page.getByRole("combobox", { name: "Theme" });
  const appearance = page.getByRole("radiogroup", { name: "Theme" });
  const root = page.locator("html");
  await expect(shortcut).toHaveValue("system");
  await expect(appearance.getByLabel("System")).toBeChecked();
  await shortcut.selectOption("dark");
  await expect(appearance.getByLabel("Dark")).toBeChecked();
  await expect(root).toHaveCSS("color-scheme", "dark");
  await page.reload();
  await expect(shortcut).toHaveValue("dark");
  await expect(root).toHaveCSS("color-scheme", "dark");
  await page.screenshot({ path: info.outputPath("theme-settings.png") });
  const other = await page.context().newPage();
  await other.goto(url);
  await expect(other.locator("html")).toHaveCSS("color-scheme", "dark");
  await appearance.getByLabel("Light").check();
  await page.emulateMedia({ colorScheme: "dark" });
  await expect(root).toHaveCSS("color-scheme", "light");
  await expect(shortcut).toHaveValue("light");
  await expect(other.locator("html")).toHaveCSS("color-scheme", "light");
  await other.close();
  await appearance.getByLabel("System").check();
  await expect(root).toHaveCSS("color-scheme", "dark");
  await expect(shortcut).toHaveValue("system");
  await page.emulateMedia({ colorScheme: "light" });
  await expect(root).toHaveCSS("color-scheme", "light");
});
