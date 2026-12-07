"use strict";

const byID = (id) => document.getElementById(id);
const part = encodeURIComponent;
const status = (message) => { byID("status").textContent = message; };
const messages = {
  access_revoked: "Votre accès à ce fil a été retiré.",
  authentication_required: "La session a expiré. Reconnectez-vous.",
  clipboard_unavailable: "Sélectionnez le texte pour le copier.",
  invalid_input: "Vérifiez les champs de la demande.",
  not_found: "Cet élément est indisponible.",
  secret_detected: "Publication refusée. Retirez les données sensibles avant de réessayer.",
  write_forbidden: "Votre accès à cet espace est en lecture seule.",
};
let space;
let spaceSelection = 0;
let thread;
let replyTo;
let source;
let refreshTimer;
let refreshGeneration = 0;
const writeControls = new Set();
const intentions = new WeakMap();
const entries = new Map();
const knownResults = new Set();
const actionLabels = new Map();

function csrfToken() {
  const cookie = document.cookie.split("; ").find((field) => field.startsWith("__Host-coord-csrf="));
  return cookie ? decodeURIComponent(cookie.slice(cookie.indexOf("=") + 1)) : "";
}

class RequestError extends Error {}

async function request(path, { method = "GET", data, key } = {}) {
  const headers = { Accept: "application/json" };
  if (data !== undefined) {
    headers["Content-Type"] = "application/json";
    headers["X-CSRF-Token"] = csrfToken();
  }
  if (key) headers["Idempotency-Key"] = key;
  try {
    const response = await fetch("/v1" + path, {
      method, headers, body: JSON.stringify(data), cache: "no-store",
    });
    const result = await response.json();
    if (!response.ok) {
      throw new RequestError(result.error?.code || "temporarily_unavailable");
    }
    return result;
  } catch (error) {
    if (error instanceof RequestError) throw error;
    throw new RequestError("temporarily_unavailable");
  }
}

async function list(path) {
  const items = [];
  let cursor;
  do {
    const page = await request(path + (cursor ? "?after=" + part(cursor) : ""));
    items.push(...(page.items || []));
    cursor = page.next;
  } while (cursor);
  return items;
}

function run(action) {
  return async (event) => {
    event?.preventDefault();
    try { await action(event); } catch (error) {
      status(messages[error.message] || "L’opération est indisponible. Réessayez dans un instant.");
    }
  };
}

async function measured(operation, action) {
  const start = performance.now();
  let outcome = "success";
  try {
    return await action();
  } catch (error) {
    outcome = error instanceof RequestError ? "request_error" : "local_error";
    throw error;
  } finally {
    try { window.coordMeasure?.(operation, outcome, performance.now() - start); } catch { /* Optional reporting. */ }
  }
}

function element(tag, value) {
  const node = document.createElement(tag);
  node.textContent = value;
  return node;
}

function button(text, fn) {
  const node = element("button", text);
  node.type = "button";
  node.addEventListener("click", fn);
  return node;
}

const actorLabel = (actor = {}) => actor.agent_id
  ? `${actor.agent_name || actor.agent_id} pour ${actor.person_name || actor.person_id}`
  : (actor.person_name || actor.person_id || "Auteur indisponible");

const dateLabel = (value) => value ? new Date(value).toLocaleString("fr-FR") : "";

const kindNames = {
  message: "Message", hypothesis: "Hypothèse", action_started: "Action lancée",
  action_result: "Résultat", action_error: "Échec de l’action", task_created: "Piste créée",
  task_claimed: "Piste attribuée", task_renewed: "Réservation renouvelée",
  task_closed: "Piste clôturée", thread_created: "Fil ouvert",
};

function writable() {
  return space?.can_write === true;
}

function showPermissions(canWrite, canManage) {
  if (!space) return;
  space.can_write = canWrite === true;
  space.can_manage_access = canManage === true;
  const canEdit = writable();
  byID("create-thread").hidden = !canEdit;
  byID("publish").hidden = !canEdit;
  byID("access").hidden = !space.can_manage_access;
  if (!canEdit) byID("create-task").hidden = true;
  for (const control of writeControls) control.hidden = !canEdit;
}

function lostAccess(error) {
  return ["access_revoked", "authentication_required", "not_found"].includes(error.message);
}

function hideThread() {
  thread = undefined;
  clearTimeout(refreshTimer);
  showPermissions(false, false);
  byID("incident").hidden = true;
  byID("heading").textContent = "Fils d’incident";
  byID("threads").replaceChildren();
  byID("entries").replaceChildren();
  byID("positions").replaceChildren();
  byID("tasks").replaceChildren();
  byID("timeline").value = "";
  byID("publish").reset();
  byID("create-task").reset();
  byID("reply").textContent = "";
  byID("task-source").textContent = "";
  intentions.delete(byID("publish"));
  intentions.delete(byID("create-task"));
  replyTo = undefined;
  source = undefined;
  entries.clear();
  knownResults.clear();
  actionLabels.clear();
  writeControls.clear();
}

function setReply(entry) {
  replyTo = entry?.entry_id;
  byID("reply").hidden = !entry;
  byID("clear-reply").hidden = !entry;
  byID("reply").textContent = entry ? "Réponse à " + actorLabel(entry.actor) : "";
  byID("body").focus();
}

function appendEntry(entry) {
  if (entries.has(entry.entry_id)) return;
  entries.set(entry.entry_id, entry);
  const div = document.createElement("li");
  div.id = "entry-" + entry.entry_id;
  const data = entry.data || {};
  div.append(element("strong", kindNames[entry.kind] || entry.kind));
  const meta = element("p", `${actorLabel(entry.actor)} · ${dateLabel(entry.accepted_at)}`);
  meta.className = "entry-meta";
  div.append(meta);
  if (entry.actor?.person_id) div.append(element("p",
    [`Personne ${entry.actor.person_id}`, entry.actor.agent_id && `Agent ${entry.actor.agent_id}`].filter(Boolean).join(" · ")));
  if (data.body || data.title) div.append(element("p", data.body || data.title));
  if (data.mentions?.length) {
    div.append(element("p", "Mentions " + data.mentions.map((m) => `${m.kind} ${m.id}`).join(", ")));
  }
  const parent = data.reply_to || data.action_id;
  if (parent) {
    const link = element("a", "Entrée liée");
    link.href = "#entry-" + part(parent);
    div.append(link);
  }
  if (entry.kind === "action_started") {
    const label = element("p", knownResults.has(entry.entry_id) ? "Résultat publié" : "Résultat inconnu");
    actionLabels.set(entry.entry_id, label);
    div.append(label);
  }
  if (data.action_id && (entry.kind === "action_result" || entry.kind === "action_error")) {
    knownResults.add(data.action_id);
    const label = actionLabels.get(data.action_id);
    if (label) label.textContent = "Résultat publié";
  }
  const controls = [
    button("Répondre", () => setReply(entry)),
    button("Créer une piste", () => {
      source = entry.entry_id;
      byID("create-task").hidden = false;
      byID("task-source").textContent = "Piste liée à l’entrée " + entry.seq;
      byID("task-title").focus();
    }),
  ];
  for (const control of controls) {
    control.hidden = !writable();
    writeControls.add(control);
    div.append(control);
  }
  byID("entries").append(div);
}

async function refreshTaskState(id, recheckedThrough = -Infinity) {
  if (thread !== id) return;
  clearTimeout(refreshTimer);
  const generation = ++refreshGeneration;
  const base = "/threads/" + part(id);
  const isCurrent = () => thread === id && refreshGeneration === generation;
  try {
    await measured("refresh_state", async () => {
      const [tasks, positions, snapshot] = await Promise.all([list(base + "/tasks"), list(base + "/read-positions"), request(base)]);
      if (!isCurrent()) return;
      const permissions = snapshot.thread || snapshot;
      showPermissions(permissions.can_write, permissions.can_manage_access);
      const stateNames = { available: "Disponible", reserved: "Réservée", closed: "Clôturée" };
      byID("tasks").replaceChildren(...tasks.map((task) => element("li",
        [task.title, stateNames[task.state || task.status], task.holder_agent_id, dateLabel(task.expires_at)].filter(Boolean).join(" · "))));
      byID("positions").replaceChildren(...positions.map((position) => element("li",
        `${position.agent_name || position.agent_id} · position ${position.ack_through}`)));
      const now = Date.now();
      const expiries = tasks.filter((task) => task.state === "reserved" && task.expires_at)
        .map((task) => Date.parse(task.expires_at)).filter((expiry) => expiry > recheckedThrough);
      const expiry = Math.min(...expiries);
      if (Number.isFinite(expiry)) {
        const delay = expiry <= now ? 0 : expiry - now + 100;
        // Recheck overdue reservations once, even if the server still sees them as reserved.
        refreshTimer = setTimeout(run(() => {
          if (isCurrent()) return refreshTaskState(id, Math.max(expiry, Date.now()));
        }), delay);
      }
    });
  } catch (error) {
    if (!isCurrent()) return;
    if (lostAccess(error)) hideThread();
    throw error;
  }
}

async function follow(id) {
  let after = "0";
  let wait = 0;
  while (thread === id) {
    let page;
    try {
      page = await measured("follow_thread",
        () => request(`/threads/${part(id)}/entries?after=${part(after)}&wait_seconds=${wait}`));
    } catch (error) {
      if (thread !== id) return;
      if (lostAccess(error)) {
        hideThread();
        throw error;
      }
      status("Connexion interrompue. Reprise du fil en cours.");
      await new Promise((resolve) => setTimeout(resolve, 2000));
      continue;
    }
    if (thread !== id) return;
    status("");
    const batch = page.entries || [];
    for (const entry of batch) appendEntry(entry);
    if (batch.length > 0) {
      after = batch.at(-1).seq;
    }
    // The entry stream may time out on its own: positions and write rights can change without entries.
    run(() => refreshTaskState(id))();
    wait = page.next ? 0 : 12;
  }
}

async function openThread(id, current) {
  thread = id;
  byID("heading").textContent = current.title;
  byID("empty").hidden = true;
  byID("incident").hidden = false;
  showPermissions(space.can_write, space.can_manage_access);
  byID("create-task").hidden = true;
  byID("timeline").hidden = true;
  run(() => refreshTaskState(id))();
  await follow(id);
}

function clearSpaceNavigation() {
  space = undefined;
  const selection = ++spaceSelection;
  const createThread = byID("create-thread");
  const access = byID("access");
  createThread.hidden = true;
  createThread.reset();
  intentions.delete(createThread);
  access.hidden = true;
  access.open = false;
  byID("set-access").reset();
  byID("threads").replaceChildren();
  byID("space-identity").textContent = "";
  byID("empty").textContent = "Choisissez un espace pour consulter ses fils.";
  status("");
  return selection;
}

function displaysSpace(target) {
  return target != null && target === space && byID("spaces").value === target.id;
}

function displaysThread(target) {
  return target != null && thread === target && displaysSpace(space);
}

async function chooseSpace() {
  const id = byID("spaces").value;
  const selection = clearSpaceNavigation();
  if (!id) return;
  const current = () => spaceSelection === selection && byID("spaces").value === id;
  let threads, spaces;
  try {
    [threads, spaces] = await Promise.all([
      measured("list_threads", () => list(`/spaces/${part(id)}/threads`)),
      measured("list_spaces", () => list("/spaces")),
    ]);
  } catch (error) {
    if (current()) throw error;
    return;
  }
  if (!current()) return;
  const permissions = spaces.find((item) => item.space_id === id);
  if (!permissions) throw new RequestError("not_found");
  const selected = { id, can_write: permissions.can_write === true, can_manage_access: permissions.can_manage_access === true };
  space = selected;
  byID("threads").replaceChildren(...threads.map((item) => {
    const link = element("a", item.title);
    link.href = "/threads/" + part(item.thread_id);
    return link;
  }));
  byID("create-thread").hidden = !space.can_write;
  byID("access").hidden = !space.can_manage_access;
  byID("space-identity").textContent = id;
  if (!thread) byID("empty").textContent = threads.length ? "Choisissez un fil." : "Cet espace n’a pas encore de fil.";
  return selected;
}

async function submit(form, path, data, onSecret, current = () => true) {
  const bytes = new TextEncoder().encode(JSON.stringify(data));
  const digest = await crypto.subtle.digest("SHA-256", bytes);
  bytes.fill(0);
  if (!current()) return null;
  const fingerprint = Array.from(new Uint8Array(digest)).join(",");
  let intent = intentions.get(form);
  if (intent?.fingerprint !== fingerprint || intent.path !== path) {
    intent = { fingerprint, path, key: crypto.randomUUID() };
    intentions.set(form, intent);
  }
  try {
    const result = await request(path, { method: "POST", data, key: intent.key });
    if (intentions.get(form) !== intent) return null;
    intentions.delete(form);
    return current() ? result : null;
  } catch (error) {
    if (error.message === "secret_detected" && intentions.get(form) === intent) {
      intentions.delete(form);
      onSecret();
    }
    if (!current()) return null;
    throw error;
  }
}

function clearIfUnchanged(field, submitted) {
  if (field.value === submitted) field.value = "";
}

byID("spaces").addEventListener("change", run(async () => {
  if (thread) {
    const id = byID("spaces").value;
    hideThread();
    clearSpaceNavigation();
    location.assign("/?space=" + part(id));
    return;
  }
  await chooseSpace();
}));
byID("clear-reply").addEventListener("click", () => setReply());
byID("create-thread").addEventListener("submit", run((event) => measured("create_thread", async () => {
  const target = space;
  const current = () => displaysSpace(target) && target.can_write;
  if (!current()) return;
  const field = byID("thread-title");
  const data = { title: field.value };
  const result = await submit(event.currentTarget, `/spaces/${part(target.id)}/threads`, data,
    () => clearIfUnchanged(field, data.title), current);
  if (result && current()) location.assign("/threads/" + part(result.thread.thread_id));
})));
byID("publish").addEventListener("submit", run((event) => measured("publish", async () => {
  const target = thread;
  const current = () => displaysThread(target) && writable();
  if (!current()) return;
  const form = event.currentTarget;
  const body = byID("body");
  const mention = byID("mention-id");
  const submittedMention = mention.value;
  const id = submittedMention.trim();
  const data = { kind: "message", body: body.value, reply_to: replyTo };
  if (id) data.mentions = [{ kind: byID("mention-kind").value, id }];
  const entry = await submit(form, `/threads/${part(target)}/entries`, data, () => {
    clearIfUnchanged(body, data.body);
    clearIfUnchanged(mention, submittedMention);
  }, current);
  if (entry && current() && body.value === data.body && mention.value === submittedMention && replyTo === data.reply_to) {
    form.reset();
    setReply();
  }
})));
byID("create-task").addEventListener("submit", run((event) => measured("create_task", async () => {
  const target = thread;
  const current = () => displaysThread(target) && writable();
  if (!current()) return;
  const form = event.currentTarget;
  const field = byID("task-title");
  const data = { title: field.value, source_entry_id: source };
  const result = await submit(form, `/threads/${part(target)}/tasks`, data,
    () => clearIfUnchanged(field, data.title), current);
  if (!current()) return;
  if (result && field.value === data.title && source === data.source_entry_id) {
    form.reset();
    form.hidden = true;
  }
  await refreshTaskState(target);
})));
byID("set-access").addEventListener("submit", run((event) => measured("set_access", async () => {
  const target = space;
  if (!displaysSpace(target) || !target.can_manage_access) return;
  const person = byID("access-person").value.trim();
  const data = {
    read: byID("access-read").checked, write: byID("access-write").checked, manage_access: byID("access-manage").checked,
  };
  try {
    await request(`/spaces/${part(target.id)}/members/${part(person)}`, { method: "PUT", data });
  } catch (error) {
    if (displaysSpace(target)) throw error;
    return;
  }
  if (!displaysSpace(target)) return;
  status("Droits enregistrés.");
  if (thread) await refreshTaskState(thread);
})));
byID("copy").addEventListener("click", run(() => measured("copy_timeline", async () => {
  const { text } = await request(`/threads/${part(thread)}/timeline`);
  try {
    await navigator.clipboard.writeText(text);
    status("Chronologie copiée.");
  } catch {
    const copy = byID("timeline");
    copy.hidden = false;
    copy.value = text;
    copy.select();
    // The fallback stays available, while the measurement reflects the local copy error.
    throw new Error("clipboard_unavailable");
  }
})));

run(async () => {
  const spaces = await measured("list_spaces", () => list("/spaces"));
  for (const item of spaces) {
    const option = element("option", item.name);
    option.value = item.space_id;
    byID("spaces").append(option);
  }
  const id = location.pathname.startsWith("/threads/") ? decodeURIComponent(location.pathname.slice(9)) : "";
  if (id) {
    const selection = spaceSelection;
    const data = await measured("open_thread", () => request("/threads/" + part(id)));
    if (spaceSelection !== selection) return;
    const current = data.thread || data;
    byID("spaces").value = current.space_id;
    const selected = await chooseSpace();
    if (displaysSpace(selected)) await openThread(id, current);
  } else {
    const selected = new URLSearchParams(location.search).get("space") ?? (spaces.length === 1 ? spaces[0].space_id : "");
    if (spaces.some((item) => item.space_id === selected)) {
      byID("spaces").value = selected;
      await chooseSpace();
    }
  }
})();
