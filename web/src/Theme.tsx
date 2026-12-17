import { createRenderEffect, createSignal, For, onCleanup } from "solid-js";
import { Dynamic } from "@solidjs/web";
import { Monitor, Moon, Sun } from "@lucide/solid";

const modes = [
  { value: "system", label: "System", icon: Monitor },
  { value: "light", label: "Light", icon: Sun },
  { value: "dark", label: "Dark", icon: Moon },
] as const;
type Mode = (typeof modes)[number]["value"];
const key = "hive.theme";

function parseMode(value: string | null): Mode {
  return value === "light" || value === "dark" ? value : "system";
}

function storedMode(): Mode {
  try {
    return parseMode(localStorage.getItem(key));
  } catch {
    return "system";
  }
}

export function createTheme() {
  const [mode, setMode] = createSignal(storedMode());
  const media = window.matchMedia?.("(prefers-color-scheme: dark)");
  const [dark, setDark] = createSignal(media?.matches ?? false);
  const onSystemChange = () => setDark(media.matches);
  const onStorage = (event: StorageEvent) => {
    if (event.key === key || event.key === null) setMode(storedMode());
  };
  media?.addEventListener("change", onSystemChange);
  window.addEventListener("storage", onStorage);
  onCleanup(() => {
    media?.removeEventListener("change", onSystemChange);
    window.removeEventListener("storage", onStorage);
  });
  createRenderEffect(
    () => (mode() === "system" ? dark() : mode() === "dark"),
    (isDark) => {
      document.documentElement.dataset.theme = isDark ? "dark" : "light";
      document
        .querySelector('meta[name="theme-color"]')
        ?.setAttribute("content", isDark ? "#141821" : "#242b37");
    },
  );
  function choose(value: Mode) {
    setMode(value);
    try {
      localStorage.setItem(key, value);
    } catch {
      // Keep the current selection even if browser storage is disabled.
    }
  }
  return { mode, choose };
}

export type Theme = ReturnType<typeof createTheme>;

export function ThemeShortcut(props: { theme: Theme }) {
  const current = () =>
    modes.find((option) => option.value === props.theme.mode())!;
  return (
    <label class="theme-shortcut" title={`Theme: ${current().label}`}>
      <Dynamic component={current().icon} size={16} aria-hidden="true" />
      <select
        aria-label="Theme"
        value={props.theme.mode()}
        onChange={(event) =>
          props.theme.choose(parseMode(event.currentTarget.value))
        }
      >
        <For each={modes}>
          {(option) => <option value={option.value}>{option.label}</option>}
        </For>
      </select>
    </label>
  );
}

export function ThemeSettings(props: { theme: Theme }) {
  return (
    <div class="section">
      <h3>Appearance</h3>
      <div class="theme-options" role="radiogroup" aria-label="Theme">
        <For each={modes}>
          {(option) => (
            <label>
              <input
                type="radio"
                name="theme"
                value={option.value}
                checked={props.theme.mode() === option.value}
                onChange={() => props.theme.choose(option.value)}
              />
              <option.icon size={16} aria-hidden="true" />
              {option.label}
            </label>
          )}
        </For>
      </div>
      <p class="theme-hint">
        System follows your device’s appearance. Your choice is saved in this
        browser.
      </p>
    </div>
  );
}
