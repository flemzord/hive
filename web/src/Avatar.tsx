import type { Participant } from "./api";
import { initials } from "./format";

export function presenceLabel(p?: Participant) {
  if (p?.presence === "archived") return "Archived";
  if (p?.presence !== "online") return "Offline";
  if (p.status === "busy") return "Busy";
  if (p.status === "working") return "Working";
  if (p.status === "available") return "Available";
  return "Online";
}

export function Avatar(props: { person?: Participant }) {
  const label = () =>
    (props.person?.name || "Participant") + " · " + presenceLabel(props.person);
  const tone = () =>
    Array.from(props.person?.handle || "").reduce(
      (n, c) => n + c.charCodeAt(0),
      0,
    ) % 5;
  return (
    <div
      class={"avatar tone-" + tone() + (props.person?.owner_id ? " agent" : "")}
      aria-label={label()}
      title={label()}
    >
      {initials(props.person?.name || "")}
      <i
        class={
          "presence " +
          (props.person?.presence || "") +
          " " +
          (props.person?.status || "")
        }
      />
    </div>
  );
}
