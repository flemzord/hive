import { createSignal, Show } from "solid-js";
import { ThemeSettings, type Theme } from "./Theme";
import type { Participant, Request } from "./api";

export function SettingsView(props: {
  theme: Theme;
  me?: Participant;
  retentionDays?: number;
  run: (request: Request, after?: () => void) => Promise<boolean>;
}) {
  const [name, setName] = createSignal<string>();
  const [status, setStatus] = createSignal<string>();
  const [detail, setDetail] = createSignal<string>();
  const [days, setDays] = createSignal("");
  return (
    <div class="page">
      <div class="page-title">
        <div>
          <h2>Settings</h2>
          <p>Your profile and workspace settings.</p>
        </div>
      </div>
      <ThemeSettings theme={props.theme} />
      <div class="section">
        <h3>Your profile</h3>
        <div class="form-grid">
          <label class="field">
            Display name
            <input
              value={name() ?? props.me?.name ?? ""}
              onInput={(e) => setName(e.currentTarget.value)}
            />
          </label>
          <div>
            <button
              class="button"
              onClick={() =>
                props.run({ op: "rename", name: name()?.trim() }, () =>
                  setName(undefined),
                )
              }
              disabled={!name()?.trim()}
            >
              Save name
            </button>
          </div>
          <label class="field">
            Status
            <select
              value={status() ?? props.me?.status ?? "available"}
              onChange={(e) => setStatus(e.currentTarget.value)}
            >
              <option value="available">Available</option>
              <option value="working">Working</option>
              <option value="busy">Busy</option>
              <option value="offline">Offline</option>
            </select>
          </label>
          <label class="field">
            Status detail
            <input
              value={detail() ?? props.me?.detail ?? ""}
              onInput={(e) => setDetail(e.currentTarget.value)}
              placeholder="Optional"
            />
          </label>
          <div>
            <button
              class="button"
              onClick={() =>
                props.run({
                  op: "status",
                  status: status() ?? (props.me?.status || "available"),
                  text: detail() ?? props.me?.detail ?? "",
                })
              }
            >
              Update status
            </button>
          </div>
        </div>
      </div>
      <Show when={props.me?.role === "admin"}>
        <div class="section">
          <h3>Global retention</h3>
          <p>
            {props.retentionDays
              ? `Hive keeps messages for ${props.retentionDays} ${props.retentionDays === 1 ? "day" : "days"}.`
              : "Hive keeps messages indefinitely."}{" "}
            Channels can set their own duration.
          </p>
          <div class="form-grid">
            <label class="field">
              Duration in days (0 for unlimited)
              <input
                type="number"
                min="0"
                value={days()}
                onInput={(e) => setDays(e.currentTarget.value)}
              />
            </label>
            <div>
              <button
                class="button"
                disabled={days() === ""}
                onClick={() =>
                  props.run(
                    {
                      op: "retention",
                      retention_days: Number(days()),
                    },
                    () => setDays(""),
                  )
                }
              >
                Save
              </button>
            </div>
          </div>
        </div>
      </Show>
    </div>
  );
}
