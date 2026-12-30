"use strict";

const REFRESH_MS = 5000;

const $ = (id) => document.getElementById(id);
let state = null;
/** The device whose pairing code is on the screen, or which is about to be revoked. */
let chosen = null;
let timer = 0;
/** Goes up when the user has to log in, so that a late answer does not bring the page back. */
let logins = 0;

class Failure extends Error {
  constructor(status, message) {
    super(message);
    this.status = status;
  }
}

async function ask(path, body) {
  const options = body && {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(body),
  };
  let answer;
  try {
    answer = await fetch(`/admin/api/${path}`, options);
  } catch {
    throw new Failure(0, "连不上中枢");
  }
  const json = await answer.json().catch(() => ({}));
  if (answer.ok) return json;
  // Without words of the relay, it is the web server in front that cannot reach it.
  const reason = answer.status >= 502 ? "中枢现在没有运行" : `中枢没有办成（${answer.status}）`;
  throw new Failure(answer.status, json.error || reason);
}

/** An element with its text or its children. Texts from the relay never become HTML. */
function make(tag, className, ...children) {
  const element = document.createElement(tag);
  if (className) element.className = className;
  element.append(...children);
  return element;
}

function ago(then) {
  const minutes = Math.floor((state.now - then) / 60);
  if (minutes < 1) return "刚才";
  if (minutes < 60) return `${minutes} 分钟前`;
  if (minutes < 24 * 60) return `${Math.floor(minutes / 60)} 小时前`;
  return `${Math.floor(minutes / 60 / 24)} 天前`;
}

function clock(time) {
  return new Date(time * 1000).toLocaleString("zh-CN", {
    month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false,
  });
}

function lasted(seconds) {
  if (seconds < 60) return `${seconds} 秒`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)} 分钟`;
  if (seconds < 86400) return `${Math.floor(seconds / 3600)} 小时`;
  return `${Math.floor(seconds / 86400)} 天`;
}

function showHealth(error) {
  const line = $("health");
  line.classList.toggle("error", Boolean(error));
  if (error) {
    line.textContent = error;
    return;
  }
  const release = state.release ? `（${state.release}）` : "";
  line.textContent = `运行正常，已运行 ${lasted(state.now - state.started_at)}，版本 ${state.version}${release}`;
}

function deviceRow(device) {
  const kind = device.kind === "host" ? "电脑" : "手机";
  let seen = make("span", "online-text", "在线");
  if (device.revoked_at) seen = `${clock(device.revoked_at)} 作废`;
  else if (!device.online) seen = device.last_seen_at ? `${ago(device.last_seen_at)}在线过` : "还没连过";
  const text = make("div", "", device.name, make("small", "", `${kind} · `, seen));
  if (device.revoked_at) return make("li", "", text);

  const revoke = make("button", "", "作废");
  revoke.setAttribute("aria-label", `作废 ${device.name}`);
  revoke.addEventListener("click", () => {
    chosen = device;
    $("revoke-title").textContent = `作废“${device.name}”？`;
    $("revoke-dialog").querySelector(".error").textContent = "";
    $("revoke-dialog").showModal();
  });
  return make("li", "", make("span", device.online ? "dot online" : "dot"), text, revoke);
}

/** Leaves alone what has not changed, so that nothing jumps while the user reads or presses. */
function fill(list, rows, empty) {
  const fresh = rows.length ? rows : [make("li", "empty", empty)];
  const same = list.children.length === fresh.length
    && fresh.every((row, i) => row.isEqualNode(list.children[i]));
  if (!same) list.replaceChildren(...fresh);
}

function show() {
  $("login").hidden = true;
  $("hub").hidden = false;
  showHealth();
  const active = state.devices.filter((device) => !device.revoked_at);
  const revoked = state.devices.filter((device) => device.revoked_at).reverse();
  active.sort((a, b) => b.online - a.online || a.id - b.id);
  fill($("devices"), active.map(deviceRow), "还没有设备");
  $("revoked").hidden = !revoked.length;
  $("revoked").querySelector("summary").textContent = `已作废的（${revoked.length}）`;
  fill($("revoked").querySelector("ul"), revoked.map(deviceRow), "");

  if ($("pair-dialog").open && chosen) {
    const device = state.devices.find((device) => device.id === chosen.id);
    $("pair-state").textContent = device?.online || device?.last_seen_at ? "已经连上了。" : "等它连上……";
  }
}

function showLogin() {
  clearTimeout(timer);
  logins += 1;
  state = null;
  for (const dialog of document.querySelectorAll("dialog[open]")) dialog.close();
  $("devices").replaceChildren();
  $("revoked").querySelector("ul").replaceChildren();
  $("hub").hidden = true;
  $("login").hidden = false;
  $("password").focus();
}

async function refresh() {
  clearTimeout(timer);
  const login = logins;
  try {
    const now = await ask("state");
    if (login !== logins) return;
    state = now;
    show();
  } catch (error) {
    if (login !== logins) return;
    if (error.status === 401) return showLogin();
    $("hub").hidden = !$("login").hidden;
    showHealth(error.message);
  }
  if (!document.hidden) {
    clearTimeout(timer);
    timer = setTimeout(refresh, REFRESH_MS);
  }
}

/** Runs while the button is off, and shows the error next to it. */
async function press(button, line, work) {
  button.disabled = true;
  line.textContent = "";
  try {
    await work();
  } catch (error) {
    if (error.status === 401 && state) showLogin();
    else line.textContent = error.message;
  } finally {
    button.disabled = false;
  }
}

$("login-form").addEventListener("submit", (event) => {
  event.preventDefault();
  press(event.submitter ?? $("login-form").querySelector("button"), $("login-error"), async () => {
    await ask("login", { password: $("password").value });
    $("password").value = "";
    $("login").hidden = true;
    await refresh();
  });
});

$("logout").addEventListener("click", () => {
  press($("logout"), $("health"), async () => {
    await ask("logout", {});
    showLogin();
  });
});

$("add").addEventListener("click", () => {
  $("add-form").reset();
  $("add-form").querySelector(".error").textContent = "";
  $("add-dialog").showModal();
});

$("add-form").addEventListener("submit", (event) => {
  event.preventDefault();
  const form = $("add-form");
  press(form.querySelector(".main"), form.querySelector(".error"), async () => {
    const added = await ask("devices", {
      name: form.elements.name.value,
      kind: form.elements.kind.value,
    });
    $("add-dialog").close();
    chosen = added;
    $("pair-title").textContent = `“${added.name}”的配对码`;
    $("pair").value = added.pair;
    if (added.qr) $("qr").replaceChildren(drawQr(added.qr));
    $("copy").textContent = "复制配对码";
    $("pair-state").textContent = "等它连上……";
    $("pair-dialog").showModal();
    await refresh();
  });
});

function drawQr({ size, path }) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", `0 0 ${size} ${size}`);
  svg.setAttribute("shape-rendering", "crispEdges");
  svg.setAttribute("role", "img");
  svg.setAttribute("aria-label", "配对二维码");
  const squares = document.createElementNS(svg.namespaceURI, "path");
  squares.setAttribute("d", path);
  svg.append(squares);
  return svg;
}

$("copy").addEventListener("click", async () => {
  try {
    await navigator.clipboard.writeText($("pair").value);
    $("copy").textContent = "已复制";
  } catch {
    $("pair").select();
    $("copy").textContent = "请手动复制";
  }
});

// The code must not stay in the page once it is closed, however that happened.
$("pair-dialog").addEventListener("close", () => {
  $("pair").value = "";
  $("qr").replaceChildren();
  chosen = null;
});

$("revoke").addEventListener("click", () => {
  press($("revoke"), $("revoke-dialog").querySelector(".error"), async () => {
    await ask(`devices/${chosen.id}/revoke`, {});
    $("revoke-dialog").close();
    await refresh();
  });
});

for (const button of document.querySelectorAll("dialog .close")) {
  button.addEventListener("click", () => button.closest("dialog").close());
}
document.addEventListener("visibilitychange", () => {
  if (document.hidden) clearTimeout(timer);
  else if (state) refresh();
});
refresh();
