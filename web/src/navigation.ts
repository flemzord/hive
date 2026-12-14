export type Page = "inbox" | "agents" | "settings";
export type Destination =
  { view: Page } | { view: "conversation"; channel: string; thread?: string };

export function channelHash(channel: string, thread?: string) {
  return `#/channel/${channel}` + (thread ? `/thread/${thread}` : "");
}

export function parseHash(hash: string): Destination | undefined {
  const page = hash.slice(2);
  if (
    hash.startsWith("#/") &&
    (page === "inbox" || page === "agents" || page === "settings")
  )
    return { view: page };
  const match = /^#\/channel\/([\w:-]+)(?:\/thread\/(\d+))?$/.exec(hash);
  if (match)
    return { view: "conversation", channel: match[1], thread: match[2] };
}
