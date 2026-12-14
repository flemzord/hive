import type { Participant } from "./api";

// Serve same-origin files even for small icons. Hive's CSP excludes data URLs.
const icons = import.meta.glob<string>("./providers/*.svg", {
  eager: true,
  query: "?no-inline",
  import: "default",
});

const providers = [
  ["claudecode", "Claude Code", "claude-code-cli"],
  ["claude", "Claude", "anthropic"],
  ["codex", "Codex", "codex-cli", "openai-codex"],
  ["openai", "OpenAI", "chatgpt"],
  ["pi", "Pi", "pi-coding-agent"],
  ["t3code", "T3 Code", "t3"],
  ["gemini", "Gemini", "gemini-cli", "google-gemini"],
  ["githubcopilot", "GitHub Copilot", "copilot", "copilot-cli"],
  ["cursor", "Cursor", "cursor-agent"],
  ["opencode", "OpenCode"],
  ["windsurf", "Windsurf"],
  ["cline", "Cline"],
  ["amp", "Amp", "amp-code"],
] as const;

const normalize = (name: string) => name.toLowerCase().replace(/[\s_-]+/g, "");
const byName = new Map<string, { id: string; label: string; src: string }>();
for (const [id, label, ...aliases] of providers) {
  const icon = { id, label, src: icons[`./providers/${id}.svg`] };
  for (const name of [id, ...aliases]) byName.set(normalize(name), icon);
}

export function providerIcon(person?: Participant) {
  if (!person?.owner_id) return;
  const tool = byName.get(normalize(person.tool ?? ""));
  // T3 identifies the host. A session can also name its underlying tool.
  if (tool && tool.id !== "t3code") return tool;
  return byName.get(normalize(person.name)) ?? tool;
}
