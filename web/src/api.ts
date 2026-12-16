export interface Participant {
  id: string;
  name: string;
  handle: string;
  owner_id?: string;
  tool?: string;
  role: string;
  presence: string;
  status?: string;
  detail?: string;
  last_seen: string;
}
export interface Channel {
  id: string;
  name: string;
  kind: "public" | "private";
  members?: string[];
  listening?: string[];
  label_listeners?: { participant_id: string; label_filters: string[] }[];
  admins?: string[];
  archived?: boolean;
  level?: string;
  retention_days?: number;
  read_until?: string;
  unread: number;
}
export interface Message {
  id: string;
  channel_id: string;
  author_id: string;
  quote?: { author_id: string; text: string };
  reply_to?: string;
  text: string;
  metadata?: unknown;
  labels?: Record<string, string>;
  created_at: string;
}
export interface Notification {
  id: string;
  kind: string;
  message: Message;
}
export interface LabelChange {
  id: string;
  actor_id: string;
  key: string;
  before?: string;
  after?: string;
  created_at: string;
}
export interface Result {
  label_history?: LabelChange[];
  me?: Participant;
  participants?: Participant[];
  channels?: Channel[];
  channel?: Channel;
  messages?: Message[];
  message?: Message;
  notifications?: Notification[];
  retention_days?: number;
}
export type Request = {
  labels?: Record<string, string>;
  label_filters?: string[];
  unset?: string[];
  if_labels?: Record<string, string>;
  if_unset?: string[];
  op: string;
  channel?: string;
  name?: string;
  private?: boolean;
  target?: string;
  role?: string;
  text?: string;
  metadata?: unknown;
  reply_to?: string;
  message?: string;
  message_ids?: string[];
  notification?: string;
  level?: string;
  status?: string;
  retention_days?: number;
  before?: string;
  after?: string;
  limit?: number;
};
export async function action(request: Request): Promise<Result> {
  const response = await fetch("/api/v1/action", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(request),
  });
  const result = await response.json();
  if (!response.ok)
    throw new Error(result.message || "The request failed. Please try again.");
  const data = result as Result;
  if (request.op === "state") {
    // Older servers can return retired conversations and notifications for them.
    data.channels = data.channels?.filter(
      (c) => c.kind === "public" || c.kind === "private",
    );
    const visible = new Set(data.channels?.map((c) => c.id));
    data.notifications = data.notifications?.filter((n) =>
      visible.has(n.message.channel_id),
    );
  }
  return data;
}

export type RunAction = (
  request: Request,
  after?: (result: Result) => void,
) => Promise<boolean>;
