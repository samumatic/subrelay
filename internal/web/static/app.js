// Everything works without this file; it saves page loads.
"use strict";
const $ = (s, at = document) => at.querySelector(s), $$ = (s, at = document) => [...at.querySelectorAll(s)];
const dialog = $("#dialog"), main = $("#main"), omni = $("#omni");

const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
if (zone && !document.cookie.includes("tz=" + encodeURIComponent(zone))) {
  document.cookie = "tz=" + encodeURIComponent(zone) + "; path=/; max-age=31536000; samesite=lax";
}

// A picture that is missing uncovers the letters behind it.
addEventListener("error", e => { if (e.target.matches?.(".pic img")) e.target.remove(); }, true);

// The field on top filters while you type, and adds when it holds a link.
const isLink = s => /^@[^\s/]{2,}$|^UC[\w-]{22}$|(youtube\.com\/.|youtu\.be\/.)/i.test(s.trim());
function filter() {
  const board = $(".board");
  if (!omni) return;
  const q = isLink(omni.value) ? "" : omni.value.trim().toLowerCase();
  omni.form.classList.toggle("link", isLink(omni.value));
  if (!board) return;
  let shown = 0;
  for (const tr of $$("tbody tr", board)) {
    tr.hidden = q !== "" && !tr.dataset.t.toLowerCase().includes(q);
    if (!tr.hidden) shown++;
  }
  const none = $("#none");
  if (none) {
    none.hidden = shown > 0;
    for (const a of $$("[data-find]", none)) a.href = a.dataset.find + encodeURIComponent(omni.value.trim());
  }
}
omni?.addEventListener("input", filter);
omni?.form.addEventListener("submit", e => {
  if (isLink(omni.value)) {
    omni.form.method = "post";
    omni.form.action = "/channels";
    $("button", omni.form).disabled = true;
  } else if ($(".board")) e.preventDefault();
});
addEventListener("keydown", e => {
  if (e.key === "/" && omni && !dialog.open && !/INPUT|SELECT|TEXTAREA/.test(document.activeElement.tagName)) { e.preventDefault(); omni.focus(); omni.select(); }
  if (e.key === "Escape" && document.activeElement === omni) { omni.value = ""; filter(); omni.blur(); }
});

// Several channels at once.
function bulk() {
  const on = $$(".pick input:checked");
  $$(".board tbody tr").forEach(tr => tr.classList.toggle("on", !!$(".pick input:checked", tr)));
  const bar = $("#bulk");
  if (!bar) return;
  bar.classList.toggle("on", on.length > 0);
  if (on.length) $("#flash")?.remove();
  $("b", bar).textContent = on.length + " selected";
  const left = shown().filter(x => !x.checked).length;
  $("#all", bar).hidden = left === 0;
  $("#all", bar).textContent = `Select all ${shown().length}`;
}
const shown = () => $$(".board tbody tr:not([hidden]) .pick input");
let last, shift = false;
// With shift, a browser marks text instead of ticking the box behind a label,
// and the click it passes on to the box does not say that shift was held.
main.addEventListener("mousedown", e => { if (e.shiftKey && e.target.closest(".pick")) e.preventDefault(); });
main.addEventListener("click", e => {
  const box = e.target.closest(".pick input");
  if (!box && e.target.closest(".pick")) shift = e.shiftKey;
  if (box) { // shift selects everything in between
    const all = shown();
    if ((e.shiftKey || shift) && last && all.includes(last)) {
      const [a, b] = [all.indexOf(last), all.indexOf(box)].sort((x, y) => x - y);
      all.slice(a, b + 1).forEach(x => { x.checked = box.checked; });
    }
    last = box;
    shift = false;
    bulk();
  }
  if (e.target.closest("#select")) main.classList.toggle("picking");
  if (e.target.closest("#all")) { shown().forEach(x => { x.checked = true; }); bulk(); }
  if (e.target.closest("#unselect")) { $$(".pick input:checked").forEach(x => { x.checked = false; }); main.classList.remove("picking"); bulk(); }
});

// Channels open on top of the list instead of leaving it.
async function part(url) {
  const res = await fetch(url, { headers: { "X-Part": "1" } });
  if (!res.ok) throw new Error(res.status);
  return res.text();
}
document.addEventListener("click", async e => {
  const a = e.target.closest("a[data-dialog]");
  if (!a || e.metaKey || e.ctrlKey || e.shiftKey || e.button) return;
  e.preventDefault();
  try {
    dialog.innerHTML = await part(a.href);
    dialog.showModal();
  } catch { location = a.href; }
});
dialog.addEventListener("click", e => { if (e.target === dialog || e.target.closest(".close")) dialog.close(); });
document.addEventListener("click", e => {
  const open = e.target.closest("[data-open]");
  if (open) { dialog.innerHTML = $("#" + open.dataset.open).innerHTML; dialog.showModal(); }
  const copy = e.target.closest("[data-copy]");
  if (copy) {
    const field = $("#" + copy.dataset.copy);
    (navigator.clipboard?.writeText(field.value) ?? Promise.reject()).catch(() => { field.select(); document.execCommand("copy"); });
    copy.lastChild.textContent = "Copied";
  }
  if (e.target.closest("#flash .x")) $("#flash").remove();
});
if ($("#flash:not(.err)")) setTimeout(() => { if (!$("#flash:hover, #flash:focus-within")) $("#flash")?.remove(); }, 9000);

// Ask before something is hard to undo; send a chosen file at once.
document.addEventListener("submit", e => {
  const ask = e.submitter?.dataset.ask ?? e.target.dataset.ask;
  if (ask && e.target.dataset.sure !== "1") {
    e.preventDefault();
    const { target, submitter } = e, box = document.createElement("div");
    box.className = "sheet";
    box.innerHTML = '<h1></h1><p class="mut"></p><div class="row"><button class="btn danger" type="button"></button><button class="btn close-it" type="button">Cancel</button></div>';
    const [title, ...rest] = ask.split("|");
    $("h1", box).textContent = title;
    $("p", box).textContent = rest.join("|");
    $(".danger", box).textContent = submitter.textContent.trim();
    $(".close-it", box).onclick = () => dialog.close();
    $(".danger", box).onclick = () => { document.body.append(target); target.hidden = true; target.dataset.sure = "1"; target.requestSubmit(submitter); };
    dialog.replaceChildren(box);
    if (!dialog.open) dialog.showModal();
    $(".close-it", box).focus();
  }
});
// Small forms: a dialog stays open with what you typed when something is wrong,
// and a switch saves at once without moving the page.
async function send(form, submitter, kind) {
  const res = await fetch(form.action, { method: "POST", headers: { "X-Part": kind }, body: new URLSearchParams(new FormData(form, submitter)) });
  const go = res.headers.get("X-Go");
  if (kind === "now" && res.ok) {
    main.innerHTML = await part(location.href);
  } else if (go) {
    const to = new URL(go, location), same = to.pathname + to.search === location.pathname + location.search;
    location = to;
    if (same) location.reload();
  } else if (res.status === 422) {
    dialog.innerHTML = await res.text();
    $("[role=alert]", dialog)?.scrollIntoView({ block: "nearest" });
  } else location.reload();
}
document.addEventListener("submit", async e => {
  const form = e.target, now = $("[data-now]", form);
  if (e.defaultPrevented || !(now || form.matches("dialog [data-part]"))) return;
  e.preventDefault();
  if (form.dataset.busy) return;
  form.dataset.busy = "1";
  try {
    const at = document.activeElement.id;
    if (now?.name === "theme") document.documentElement.dataset.theme = form.elements.theme.value;
    await send(form, e.submitter, now ? "now" : "1");
    if (now && at) document.getElementById(at)?.focus();
  } catch { location.reload(); } finally { delete form.dataset.busy; }
});
const show = $("a[data-show]");
if ($("#fresh")) { // shown once, so it must not hide below the fold after the reload
  history.scrollRestoration = "manual";
  $("#keys").scrollIntoView();
}
if (show) { history.replaceState(null, "", location.pathname); show.click(); }

document.addEventListener("change", e => {
  if (e.target.matches(".drop input[type=file]") && e.target.files.length) { $("b", e.target.closest(".drop")).textContent = "Reading the file"; e.target.form.requestSubmit(); }
  if (e.target.matches("[data-now]")) e.target.form.requestSubmit();
  if (e.target.matches("[data-all]")) $$("input[name=on]", $("#" + e.target.dataset.all)).forEach(x => { x.checked = e.target.checked; });
  if (e.target.closest("#review")) tally();
});
function tally() {
  const go = $("#apply");
  if (!go) return;
  const n = $$("#review input[name=on]:checked").length;
  go.textContent = n === 0 ? go.form.dataset.none ?? "Change nothing" : go.form.dataset.adds ? `Follow ${n} channel${n === 1 ? "" : "s"}` : n === 1 ? "Make 1 change" : `Make ${n} changes`;
}
tally();

// Files can be dropped anywhere.
let depth = 0;
const files = e => omni && e.dataTransfer?.types.includes("Files");
addEventListener("dragenter", e => { if (files(e) && ++depth) document.body.classList.add("dropping"); });
addEventListener("dragleave", e => { if (files(e) && --depth <= 0) { depth = 0; document.body.classList.remove("dropping"); } });
addEventListener("dragover", e => { if (files(e)) e.preventDefault(); });
addEventListener("drop", e => {
  if (!files(e)) return;
  e.preventDefault();
  depth = 0;
  document.body.classList.remove("dropping");
  const input = $(".drop input[type=file]") ?? $("#anyfile");
  input.files = e.dataTransfer.files;
  input.form.requestSubmit();
});

// Fetch the page again when a sync changed something, but never under
// somebody's hands.
let seen = document.body.dataset.beat, timer;
async function pulse() {
  clearTimeout(timer);
  let wait = 30000;
  if (!document.hidden) {
    try {
      const res = await fetch("/pulse");
      if (res.status === 401) { location.reload(); return; }
      const { v, busy } = await res.json();
      if (busy) wait = 2500;
      if (v !== seen) {
        const typing = main.contains(document.activeElement) && /INPUT|SELECT/.test(document.activeElement.tagName);
        if (dialog.open || typing || $(".pick input:checked") || $("details[open]", main)) wait = 2500;
        else { main.innerHTML = await part(location.href); seen = v; filter(); }
      }
    } catch { /* offline: try again later */ }
  }
  timer = setTimeout(pulse, wait);
}
if (seen) {
  timer = setTimeout(pulse, 1500);
  document.addEventListener("visibilitychange", () => { if (!document.hidden) pulse(); });
}

// Google confirms the code on another page or device.
const code = $("#code");
if (code) {
  const ask = async () => {
    const res = await fetch("/connect/youtube/status").then(r => r.json()).catch(() => ({ wait: true }));
    if (res.to) location = res.to;
    else if (res.error) { $("#waiting").textContent = res.error; $("#waiting").classList.add("bad"); }
    else setTimeout(ask, code.dataset.wait * 1000);
  };
  setTimeout(ask, code.dataset.wait * 1000);
}
filter();
