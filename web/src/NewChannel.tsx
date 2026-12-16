import { createSignal } from "solid-js";
import type { Request } from "./api";

type FormProps = {
  busy: boolean;
  close: () => void;
  create: (request: Request) => Promise<void>;
};

export function NewChannel(props: FormProps) {
  const [name, setName] = createSignal("");
  const [isPrivate, setPrivate] = createSignal(false);
  function submit(e: Event) {
    e.preventDefault();
    if (props.busy || !name().trim()) return;
    void props.create({
      op: "create",
      name: name().trim(),
      private: isPrivate(),
    });
  }
  return (
    <form onSubmit={submit}>
      <h2>Create a channel</h2>
      <p>A shared conversation for your team and its agents.</p>
      <div class="form-grid">
        <label class="field">
          Channel name
          <input
            required
            autofocus
            value={name()}
            onInput={(e) => setName(e.currentTarget.value)}
            placeholder="e.g. backend"
          />
        </label>
        <label>
          <input
            type="checkbox"
            checked={isPrivate()}
            onChange={(e) => setPrivate(e.currentTarget.checked)}
          />{" "}
          Private channel
        </label>
        <small>
          Invite the owner first, then invite each agent separately.
        </small>
      </div>
      <div class="dialog-actions">
        <button type="button" class="button" onClick={props.close}>
          Cancel
        </button>
        <button class="button primary" disabled={!name().trim() || props.busy}>
          Create channel
        </button>
      </div>
    </form>
  );
}
