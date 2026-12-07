const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const { test } = require("node:test");
const vm = require("node:vm");

test("the browser sends fixed telemetry metadata to the same-origin receiver", () => {
  const requests = [];
  const window = {};
  const document = {cookie: "__Host-coord-csrf=fixture-proof"};
  vm.runInNewContext(
    readFileSync(join(__dirname, "../../internal/httpapi/static/browser_telemetry.js"), "utf8"),
    { window, document, fetch: (url, options) => {
      requests.push({url, options});
      return Promise.reject(new Error("synthetic transport failure"));
    }},
  );
  window.coordMeasure("open_thread", "local_error", 25.4);
  window.coordMeasure("follow_thread", "success", 322132);
  window.coordMeasure("fixture-resource", "success", 21);
  window.coordMeasure("open_thread", "fixture-error", 21);
  document.cookie = "";
  window.coordMeasure("open_thread", "local_error", 68);
  assert.equal(requests.length, 2);
  assert.deepEqual(requests.map(({url, options}) => [url, options.method, JSON.parse(options.body)]), [
    ["/v1/browser-telemetry", "POST", {operation: "open_thread", outcome: "local_error", duration_ms: 25}],
    ["/v1/browser-telemetry", "POST", {operation: "follow_thread", outcome: "success", duration_ms: 120000}],
  ]);
  assert.equal(requests[0].options.headers["X-CSRF-Token"], "fixture-proof");
  assert.equal(requests[0].options.referrerPolicy, "origin");
});
