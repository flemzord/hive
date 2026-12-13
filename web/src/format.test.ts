import { describe, expect, it } from "vitest";
import { safeMarkdown, initials, displayTime } from "./format";

describe("message presentation", () => {
  it("renders Markdown without executing untrusted content", () => {
    const html = safeMarkdown(
      "**Hello** <img src=x onerror=alert(1)> [link](javascript:alert(1))",
    );
    expect(html).toContain("<strong>Hello</strong>");
    expect(html).not.toContain("onerror");
    expect(html).not.toContain("javascript:");
  });
  it("preserves code blocks and lists", () => {
    expect(safeMarkdown("```go\nhello\n```\n\n- one")).toContain("<pre>");
    expect(safeMarkdown("```go\nhello\n```\n\n- one")).toContain(
      "<li>one</li>",
    );
  });
  it("calculates initials even when the name is empty", () => {
    expect(initials("Alice Martin")).toBe("AM");
    expect(initials("")).toBe("?");
  });
  it("handles invalid dates", () => expect(displayTime("invalid")).toBe(""));
});

it("highlights mentions outside code and links", () => {
  const container = document.createElement("div");
  container.innerHTML = safeMarkdown(
    "Hello @alice and @here, `@code` [@link](https://example.com)",
  );
  expect(
    [...container.querySelectorAll(".mention")].map((e) => e.textContent),
  ).toEqual(["@alice", "@here"]);
  expect(container.querySelector("code")?.textContent).toBe("@code");
  expect(container.querySelector("a")?.textContent).toBe("@link");
});
it("removes interactive elements, attributes and unsafe URLs from untrusted HTML", () => {
  const html = safeMarkdown(
    '<form><button>action</button><input value="x"></form><span style="color:red" onclick="alert(1)">text</span> [trap](javascript:alert(1))',
  );
  expect(html).not.toMatch(/<(form|button|input)/i);
  expect(html).not.toMatch(/style=|onclick=|href=["']javascript:/i);
});

it("respects mention boundaries and preserves safe links", () => {
  const node = document.createElement("div");
  node.innerHTML = safeMarkdown(
    "λ@alice email@example.com (@alice). [documentation](https://example.com)",
  );
  expect(
    [...node.querySelectorAll(".mention")].map((e) => e.textContent),
  ).toEqual(["@alice"]);
  expect(
    node.querySelector('a[href="https://example.com"]')?.getAttribute("href"),
  ).toBe("https://example.com");
});
