"use strict";

(() => {
  const operations = new Set([
    "list_spaces", "list_threads", "open_thread", "follow_thread", "refresh_state",
    "create_thread", "publish", "create_task", "set_access", "copy_timeline",
  ]);
  const outcomes = new Set(["success", "request_error", "local_error"]);
  const csrfPrefix = "__Host-coord-csrf=";

  window.coordMeasure = (operation, outcome, durationMS) => {
    if (!operations.has(operation) || !outcomes.has(outcome) || !Number.isFinite(durationMS)) return;
    const cookie = document.cookie.split("; ").find((field) => field.startsWith(csrfPrefix));
    if (!cookie) return;
    const duration = Math.max(0, Math.min(120000, Math.round(durationMS)));
    void fetch("/v1/browser-telemetry", {
      method: "POST",
      credentials: "same-origin",
      mode: "same-origin",
      referrerPolicy: "origin",
      redirect: "error",
      keepalive: true,
      headers: {"Content-Type": "application/json", "X-CSRF-Token": cookie.slice(csrfPrefix.length)},
      body: JSON.stringify({operation, outcome, duration_ms: duration}),
    }).catch(() => {});
  };
})();
