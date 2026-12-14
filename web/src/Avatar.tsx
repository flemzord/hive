import { createMemo, Show } from "solid-js";
import { providerIcon } from "./providerIcon";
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
  const icon = createMemo(() => providerIcon(props.person));
  const label = () => {
    const name = props.person?.name || "Participant";
    const tool = icon()?.label;
    return [
      name,
      tool?.toLowerCase() !== name.toLowerCase() && tool,
      presenceLabel(props.person),
    ]
      .filter(Boolean)
      .join(" · ");
  };
  return (
    <div
      class={"avatar" + (props.person?.owner_id ? " agent" : "")}
      role="img"
      data-provider={icon()?.id}
      aria-label={label()}
      title={label()}
    >
      <Show when={icon()} fallback={initials(props.person?.name || "")}>
        {(brand) => <img src={brand().src} alt="" width="21" height="21" />}
      </Show>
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
