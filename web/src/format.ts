import DOMPurify from "dompurify";
import { marked } from "marked";

export const modifierKey = /Mac|iPhone|iPad/.test(navigator.platform)
  ? "⌘"
  : "Ctrl";

export function safeMarkdown(source: string): string {
  const html = DOMPurify.sanitize(
    marked.parse(source, { async: false, breaks: true }) as string,
    {
      ALLOWED_TAGS: [
        "p",
        "br",
        "strong",
        "em",
        "del",
        "blockquote",
        "pre",
        "code",
        "ul",
        "ol",
        "li",
        "a",
        "h1",
        "h2",
        "h3",
        "h4",
        "h5",
        "h6",
        "hr",
        "table",
        "thead",
        "tbody",
        "tr",
        "th",
        "td",
      ],
      ALLOWED_ATTR: ["href", "title"],
      ALLOW_DATA_ATTR: false,
      ALLOW_ARIA_ATTR: false,
    },
  );
  const template = document.createElement("template");
  template.innerHTML = html;
  const walker = document.createTreeWalker(
    template.content,
    NodeFilter.SHOW_TEXT,
  );
  const nodes: Text[] = [];
  while (walker.nextNode()) nodes.push(walker.currentNode as Text);
  for (const node of nodes) {
    if (node.parentElement?.closest("pre, code, a")) continue;
    const value = node.data;
    const pattern =
      /(^|[^\p{L}\p{N}_@])(@[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9_-])?)/gu;
    let match: RegExpExecArray | null,
      cursor = 0;
    const fragment = document.createDocumentFragment();
    while ((match = pattern.exec(value))) {
      const start = match.index + match[1].length;
      fragment.append(document.createTextNode(value.slice(cursor, start)));
      const mention = document.createElement("span");
      mention.className = "mention";
      mention.textContent = match[2];
      fragment.append(mention);
      cursor = start + match[2].length;
    }
    if (cursor) {
      fragment.append(document.createTextNode(value.slice(cursor)));
      node.replaceWith(fragment);
    }
  }
  return template.innerHTML;
}
export function initials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  return parts.length
    ? parts
        .slice(0, 2)
        .map((p) => Array.from(p)[0])
        .join("")
        .toLocaleUpperCase("en")
    : "?";
}
export function displayTime(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.valueOf())
    ? ""
    : new Intl.DateTimeFormat("en-US", {
        hour: "2-digit",
        minute: "2-digit",
      }).format(date);
}
