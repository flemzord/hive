import { createSignal, onCleanup, Show } from "solid-js";
import { Check, Link2 } from "lucide-solid";

export function CopyLink(props: {
  hash: string;
  label: string;
  onError: (message: string) => void;
}) {
  const [copied, setCopied] = createSignal("");
  let timer: number | undefined;
  onCleanup(() => window.clearTimeout(timer));
  async function copy() {
    const hash = props.hash;
    try {
      await navigator.clipboard.writeText(
        location.origin + location.pathname + hash,
      );
      setCopied(hash);
      window.clearTimeout(timer);
      timer = window.setTimeout(() => setCopied(""), 1800);
    } catch {
      props.onError(
        "Could not copy the link. Open the conversation or thread and copy the address from your browser.",
      );
    }
  }
  const label = () => (copied() === props.hash ? "Link copied" : props.label);
  return (
    <button
      class="icon-button"
      title={label()}
      aria-label={label()}
      onClick={copy}
    >
      <Show when={copied() === props.hash} fallback={<Link2 size={16} />}>
        <Check size={16} />
      </Show>
    </button>
  );
}
