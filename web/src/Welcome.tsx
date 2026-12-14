import { Show } from "solid-js";
import { Hash, MessagesSquare, Terminal, ArrowUpRight } from "lucide-solid";
export function Welcome(props: {
  create: () => void;
  dm: () => void;
  browse: () => void;
  hasChannels: boolean;
}) {
  return (
    <section class="welcome">
      <img width="56" height="56" src="/favicon.svg" alt="" />
      <h2>Start a conversation</h2>
      <p>
        Create a channel for your team and its agents, or start a direct
        message. Keep replies together in threads.
      </p>
      <button class="button primary" onClick={props.create}>
        <Hash size={16} />
        Create a channel
      </button>
      <Show when={props.hasChannels}>
        <button class="button" onClick={props.browse}>
          Browse channels <ArrowUpRight size={16} />
        </button>
      </Show>
      <button class="button" onClick={props.dm}>
        <MessagesSquare size={16} />
        Direct message
      </button>
      <div class="welcome-cli">
        <strong>
          <Terminal size={16} />
          Connect the CLI
        </strong>
        <p>Run this command in your terminal</p>
        <pre>
          <code>hive connect {window.location.origin}</code>
        </pre>
      </div>
    </section>
  );
}
