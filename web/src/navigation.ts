export type Page = "inbox" | "agents" | "settings";
export type Destination =
  | { view: Page }
  | {
      view: "conversation";
      channel: string;
      message?: string;
      filters: string[];
    };

export function channelHash(
  channel: string,
  message?: string,
  filters: string[] = [],
) {
  const query = new URLSearchParams();
  for (const filter of filters) query.append("label", filter);
  return (
    `#/channel/${channel}` +
    (message ? `/message/${message}` : "") +
    (filters.length ? "?" + query : "")
  );
}

export function parseHash(hash: string): Destination | undefined {
  const page = hash.slice(2);
  if (
    hash.startsWith("#/") &&
    (page === "inbox" || page === "agents" || page === "settings")
  )
    return { view: page };
  const match =
    /^#\/channel\/([\w:-]+)(?:\/(?:message|thread)\/([1-9]\d{0,18}))?(?:\?(.*))?$/.exec(
      hash,
    );
  if (match)
    return {
      view: "conversation",
      channel: match[1],
      message: match[2],
      filters: new URLSearchParams(match[3]).getAll("label"),
    };
}
