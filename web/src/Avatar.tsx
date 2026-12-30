import { GitPullRequest, Siren } from "@lucide/solid";
import { createMemo, Show } from "solid-js";
import { providerIcon } from "./providerIcon";
import type { Participant } from "./api";
import { initials } from "./format";

export function presenceLabel(p?: Participant) {
  if (p?.presence === "archived") return "Archived";
  if (p?.presence !== "online") return "Offline";
  if (p.status === "busy") return "Busy";
  if (p.status === "working") return "Working";
  if (!p.owner_id && p.status === "available") return "Available";
  return "Online";
}

export function Avatar(props: { person?: Participant; listening?: boolean }) {
  const icon = createMemo(() => providerIcon(props.person));
  const label = () => {
    if (props.person?.role === "integration")
      return `${props.person.name} integration`;
    const name = props.person?.name || "Participant";
    const tool = icon()?.label;
    return [
      name,
      tool?.toLowerCase() !== name.toLowerCase() && tool,
      props.listening ? "Listening" : presenceLabel(props.person),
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
      <Show
        when={props.person?.role !== "integration"}
        fallback={
          props.person?.id === "i:incidentio" ? (
            <Siren size={16} />
          ) : (
            <GitPullRequest size={16} />
          )
        }
      >
        <Show when={icon()} fallback={initials(props.person?.name || "")}>
          {(brand) => <img src={brand().src} alt="" width="21" height="21" />}
        </Show>
        <i
          class={
            "presence " +
            (props.listening ? "listening" : props.person?.presence || "") +
            " " +
            (props.person?.status || "")
          }
        />
      </Show>
    </div>
  );
}
