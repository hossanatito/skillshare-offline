// Skillshare Offline's page. It talks to the app only through the generated
// bindings and three events the app sends: "state", "progress" and "log".
// Titles and messages come from the app, so they are escaped on their way
// into the page, like anything from outside.

import {Events} from "@wailsio/runtime";
import {Service} from "../bindings/github.com/hossanatito/skillshare-offline/gui";
import {drawIcons, icon} from "./icons.js";
import {leavePlayer, openFolder, playerKey, refreshLibrary, wireLibrary} from "./library.js";

const FFMPEG_SITE = "https://ffmpeg.org/download.html";

// The states in which the lessons of a class can be ticked.
const PICKABLE = new Set(["ready", "done", "cancelled", "failed"]);

const $ = (id) => document.getElementById(id);
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
// What went wrong, as the app said it.
const text = (err) => String(err?.message ?? err).replace(/^Error:\s*/, "");

// ---------- the picture of the app ----------
let state = null;
const cards = new Map();  // job id -> { el, key }: its card, and what it shows
const drafts = new Map(); // job id -> ticks, quality and resources the user is changing
let adding = false;
let dismissedUpdate = "";
let errorTimer = null;

// ---------- sizes and times, for people ----------
function bytes(n) {
    if (!(n > 0)) return "0 B";
    const units = ["B", "KB", "MB", "GB"];
    let i = 0;
    while (n >= 1024 && i < units.length - 1) {
        n /= 1024;
        i++;
    }
    return (i === 0 || n >= 100 ? Math.round(n) : n.toFixed(1)) + " " + units[i];
}

function speed(n) {
    return n > 0 ? bytes(n) + "/s" : "";
}

function eta(seconds) {
    if (!(seconds >= 0)) return "estimating…";
    if (seconds < 2) return "almost done";
    if (seconds < 60) return "about " + Math.round(seconds) + " s left";
    const minutes = Math.round(seconds / 60);
    if (minutes < 60) return "about " + minutes + " min left";
    return "about " + Math.floor(minutes / 60) + " h " + String(minutes % 60).padStart(2, "0") + " min left";
}

const plural = (n, word, many = word + "s") => `${n} ${n === 1 ? word : many}`;

// ---------- messages ----------
function showError(message, kind = "bad") {
    clearTimeout(errorTimer);
    $("add-error").textContent = message;
    $("add-error").hidden = !message;
    $("add-error").classList.toggle("note", kind === "note");
    if (message) errorTimer = setTimeout(() => showError(""), kind === "note" ? 9000 : 12000);
}

// showNote says how something went that isn't a failure.
const showNote = (message) => showError(message, "note");

// ---------- the license ----------
// Until the app is activated, the activation form covers it and the rest of
// the page takes no input. The app refuses downloads all the same; this only
// says so up front.
const PLANS = {lifetime: "Lifetime", daily: "Daily", weekly: "Weekly", monthly: "Monthly", yearly: "Yearly", custom: "Custom"};
const PER = {day: "today", week: "this week", month: "this month", year: "this year", total: "in total"};
const when = (ms) => new Date(ms).toLocaleString(undefined, {dateStyle: "medium", timeStyle: "short"});

function quotaText(q) {
    if (!q?.period) return "—";
    if (q.limit == null) return `Unlimited (${q.used} ${PER[q.period] ?? ""})`;
    let s = `${q.used} of ${q.limit} used ${PER[q.period] ?? ""}`;
    if (q.resets_at) s += ` · resets ${when(q.resets_at)}`;
    return s;
}

function renderLicense(lic) {
    const locked = !lic.active;
    const gate = $("gate");
    if (gate.hidden !== !locked) {
        gate.hidden = !locked;
        document.querySelector(".shell").inert = locked;
        if (locked) setTimeout(() => $("gate-key").focus(), 0);
    }
    $("gate-device").textContent = lic.deviceId ?? "";
    if (locked) {
        const configured = lic.configured !== false;
        $("gate-key").disabled = $("gate-button").disabled = !configured;
        // "Not activated" is what the form already says; anything else is news.
        const problem = lic.problem && !/isn't activated/.test(lic.problem) ? lic.problem : "";
        if (!$("gate-error").dataset.busy) {
            $("gate-error").textContent = problem;
            $("gate-error").hidden = !problem;
        }
    }
    $("l-key").textContent = lic.key || "—";
    $("l-customer").textContent = lic.customer || "—";
    $("l-plan").textContent = PLANS[lic.plan] ?? (lic.plan || "—");
    $("l-expires").textContent = lic.expiresAt ? when(lic.expiresAt) : lic.plan ? "Never" : "—";
    $("l-quota").textContent = quotaText(lic.quota);
    $("l-checked").textContent = lic.checkedAt ? when(lic.checkedAt) : "—";
}

function wireLicense() {
    $("gate-form").addEventListener("submit", async (e) => {
        e.preventDefault();
        const key = $("gate-key").value.trim();
        if (!key) return;
        $("gate-button").disabled = true;
        $("gate-button").textContent = "Activating…";
        $("gate-error").dataset.busy = "1";
        $("gate-error").hidden = true;
        try {
            const lic = await Service.ActivateLicense(key);
            $("gate-key").value = "";
            renderLicense(lic);
        } catch (err) {
            $("gate-error").textContent = text(err);
            $("gate-error").hidden = false;
        } finally {
            delete $("gate-error").dataset.busy;
            $("gate-button").disabled = false;
            $("gate-button").textContent = "Activate";
        }
    });
    $("l-refresh").addEventListener("click", async () => {
        $("l-result").textContent = "Checking…";
        try {
            renderLicense(await Service.RefreshLicense());
            $("l-result").textContent = "The license is good.";
        } catch (err) {
            $("l-result").textContent = text(err);
        }
    });
    $("l-deactivate").addEventListener("click", async () => {
        if (!confirm("Deactivate this computer? The app stops working here until it is activated again.")) return;
        try {
            await Service.DeactivateLicense();
            $("l-result").textContent = "";
            renderLicense(await Service.LicenseStatus());
        } catch (err) {
            $("l-result").textContent = text(err);
        }
    });
}

// ---------- the state the app sends ----------
function showState(next) {
    // A class without lessons or resources comes without the lists, so they
    // are put here rather than asked for all over.
    next.jobs ??= [];
    for (const job of next.jobs) {
        job.lessons ??= [];
        job.resources ??= [];
    }
    state = next;
    applyTheme(next.settings.theme ?? "");
    renderLicense(next.license ?? {});
    $("version").textContent = next.version === "dev" ? "" : "version " + next.version;
    renderBanners();
    renderJobs();
    if (!$("settings").hidden) fillSettings();
    noticeSaved(next.jobs);
}

// When more lessons are saved, the library has more to show. It is read
// again then, once things quieten down.
let savedKey = null;
let libraryTimer = null;
function noticeSaved(jobs) {
    const key = jobs.map((j) => `${j.id}:${j.lessonsDone}`).join(",") + "|" + state.settings.outputDir;
    if (key === savedKey) return;
    const first = savedKey === null;
    savedKey = key;
    clearTimeout(libraryTimer);
    libraryTimer = setTimeout(refreshLibrary, first ? 0 : 1500);
}

// folderOf is the name of a class' folder, the last part of its path.
const folderOf = (dir) => String(dir ?? "").split(/[\\/]/).filter(Boolean).pop() ?? "";

// The runtime drops a listener that fails, and says nothing: from then on
// the window would show nothing new, quietly. So a failure is caught, shown
// and put in the log.
async function windowFailed(err) {
    showError("Something went wrong in this window: " + text(err));
    try {
        await Service.WindowFailed(String(err?.stack || err));
    } catch {
        // The log is the only place this could be said; nothing left to do.
    }
}

const guarded = (handle) => (event) => {
    try {
        handle(event.data);
    } catch (err) {
        windowFailed(err);
    }
};

function renderBanners() {
    const s = state;
    const out = [];
    if (!s.settings.cookieFile) {
        out.push(banner(
            "To download, the app needs your Skillshare sign-in as a <code>cookies.txt</code> file. In the browser you are signed in with, use an extension such as “Get cookies.txt LOCALLY” to export Skillshare's cookies, then choose the file here.",
            `<button class="primary" data-do="pick-cookies">Choose cookies.txt</button>`));
    } else if (s.cookiesProblem) {
        out.push(banner(
            `The cookies file can't be used (${esc(s.cookiesProblem)}). Export it again and choose the new file.`,
            `<button class="primary" data-do="pick-cookies">Choose cookies.txt</button>`, "warn"));
    }
    if (s.settings.cookieFile && !s.cookiesProblem && s.signInWarning) {
        const message = s.signInWarning.charAt(0).toUpperCase() + s.signInWarning.slice(1);
        out.push(banner(`${esc(message)}.`,
            `<button data-do="signin-help">How to export it</button><button class="primary" data-do="pick-cookies">Choose cookies.txt</button>`, "warn"));
    }
    if (!s.ffmpeg) {
        out.push(banner(
            `<strong>ffmpeg is missing.</strong> It is a free program that joins each lesson's sound and picture. Download it from ffmpeg.org, unpack it, and put <code>ffmpeg.exe</code> next to this app or choose it here. Until then, classes can be saved without their videos only.`,
            `<button data-do="ffmpeg-site">ffmpeg.org</button><button class="primary" data-do="pick-ffmpeg">Choose ffmpeg.exe</button>`, "warn"));
    }
    if (s.settingsFile) {
        out.push(banner(`The settings file couldn't be read, so the defaults are in use: ${esc(s.settingsFile)}`, "", "warn"));
    }
    if (s.update && s.update.version !== dismissedUpdate) {
        out.push(banner(
            `Version ${esc(s.update.version)} is available.`,
            `<button class="primary" data-do="release">Open the release page</button><button class="dismiss" data-do="dismiss-update" aria-label="Dismiss">×</button>`));
    }
    $("banners").innerHTML = out.join("");
}

function banner(message, actions = "", kind = "") {
    return `<div class="banner ${kind}">${icon(kind === "warn" ? "warning-circle" : "info")}<p>${message}</p>${actions ? `<div class="actions">${actions}</div>` : ""}</div>`;
}

function jobOf(id) {
    return (state.jobs ?? []).find((job) => job.id === id);
}

// ---------- class cards ----------
function renderJobs() {
    const jobs = state.jobs ?? [];
    const kept = new Set();
    for (const job of jobs) {
        kept.add(job.id);
        let card = cards.get(job.id);
        if (!card) {
            const el = document.createElement("article");
            el.className = "card";
            el.dataset.id = job.id;
            $("jobs").appendChild(el);
            card = { el, key: "" };
            cards.set(job.id, card);
        }
        const draft = drafts.get(job.id);
        // The card also looks different with and without ffmpeg.
        const key = JSON.stringify([job, draft && [draft.quality, draft.resources, [...draft.ticks]], state.ffmpeg, state.covers?.[job.id]]);
        if (key === card.key) continue; // nothing changed for this class
        card.key = key;
        // Keep the keyboard where it was, across the redraw.
        const focused = card.el.contains(document.activeElement) ? document.activeElement.dataset.k : null;
        card.el.classList.toggle("running", job.state === "running");
        card.el.classList.toggle("collapsed", !!job.collapsed);
        card.el.innerHTML = cardHTML(job, draft);
        if (focused) card.el.querySelector(`[data-k="${focused}"]`)?.focus();
        if (job.state === "running") followTheLessonOn(card.el);
    }
    for (const id of cards.keys()) {
        if (!kept.has(id)) {
            cards.get(id).el.remove();
            cards.delete(id);
            drafts.delete(id);
        }
    }
    // Ticks that weren't sent for downloading are dropped once the class is
    // on its way.
    for (const id of drafts.keys()) {
        if (!PICKABLE.has(jobOf(id)?.state)) drafts.delete(id);
    }
    $("empty").hidden = jobs.length > 0;
    $("clear-history").disabled = jobs.length === 0;
    arrangeJobs();
    // Pause all while something is on its way; resume all once it is all paused.
    const active = jobs.some((j) => j.state === "running" || (j.state === "queued" && !j.waiting));
    $("pause-all").hidden = !active;
    $("resume-all").hidden = active || !jobs.some((j) => j.state === "paused");
    $("check-all").hidden = !jobs.some(checkable);
    renderStats(jobs);
    $("empty-output").textContent = state.settings.outputDir;
}

// ---------- search, filter and sort ----------
// The filter and the order are kept between starts; the search isn't.
const listView = {
    filter: localStorage.getItem("jobFilter") || "all",
    sort: localStorage.getItem("jobSort") || "added",
    search: "",
};

// The groups the filter shows.
const GROUPS = {
    all: () => true,
    active: (j) => ["loading", "queued", "running", "paused"].includes(j.state) || j.checking,
    done: (j) => j.state === "done",
    problem: (j) => j.state === "failed" || j.state === "cancelled",
};

const byText = (pick) => (a, b) => (pick(a) || "\uffff").localeCompare(pick(b) || "\uffff", undefined, { sensitivity: "base", numeric: true });
const SORTS = {
    added: (a, b) => Number(a.id) - Number(b.id),
    newest: (a, b) => Number(b.id) - Number(a.id),
    title: byText((j) => j.title),
    teacher: (a, b) => byText((j) => j.teacher)(a, b) || byText((j) => j.title)(a, b),
};

// foldText makes text comparable whatever its case and accents.
const foldText = (text) => String(text ?? "").normalize("NFD").replace(/[\u0300-\u036f]/g, "").toLowerCase();

function matches(job) {
    if (!GROUPS[listView.filter](job)) return false;
    const words = foldText(listView.search).split(/\s+/).filter(Boolean);
    if (!words.length) return true;
    const hay = foldText(`${job.title} ${job.teacher} ${job.url}`);
    return words.every((w) => hay.includes(w));
}

// arrangeJobs shows the cards that match, in the chosen order. Cards are
// only moved when the order changed, so nothing redraws for nothing.
function arrangeJobs() {
    const jobs = state?.jobs ?? [];
    $("list-tools").hidden = jobs.length < 2;
    for (const [name, test] of Object.entries(GROUPS)) $("count-" + name).textContent = String(jobs.filter(test).length);
    const sorted = [...jobs].sort(SORTS[listView.sort] ?? SORTS.added);
    let shown = 0;
    const list = $("jobs");
    sorted.forEach((job, i) => {
        const el = cards.get(job.id)?.el;
        if (!el) return;
        const show = jobs.length < 2 || matches(job);
        el.hidden = !show;
        if (show) shown++;
        if (list.children[i] !== el) list.insertBefore(el, list.children[i] ?? null);
    });
    $("jobs-none").hidden = jobs.length === 0 || shown > 0;
}

function wireListTools() {
    $("job-sort").value = listView.sort;
    for (const radio of document.querySelectorAll('input[name="job-filter"]')) {
        radio.checked = radio.value === listView.filter;
        radio.addEventListener("change", () => {
            listView.filter = radio.value;
            localStorage.setItem("jobFilter", radio.value);
            arrangeJobs();
        });
    }
    $("job-sort").addEventListener("change", (event) => {
        listView.sort = event.target.value;
        localStorage.setItem("jobSort", listView.sort);
        arrangeJobs();
    });
    $("job-search").addEventListener("input", (event) => {
        listView.search = event.target.value;
        arrangeJobs();
    });
    $("jobs-reset").addEventListener("click", () => {
        listView.search = "";
        $("job-search").value = "";
        listView.filter = "all";
        localStorage.setItem("jobFilter", "all");
        document.querySelector('input[name="job-filter"][value="all"]').checked = true;
        arrangeJobs();
    });
    // A picture that can't be loaded leaves the letter under it.
    $("jobs").addEventListener("error", (event) => {
        if (event.target.tagName === "IMG") {
            event.target.parentElement?.classList.remove("has-cover");
            event.target.remove();
        }
    }, true);
}

// ---------- storage ----------
let storageBusy = false;

async function refreshStorage() {
    if (storageBusy) return;
    storageBusy = true;
    $("storage-error").hidden = true;
    $("storage-refresh").disabled = true;
    try {
        renderStorage(await Service.Storage());
    } catch (err) {
        $("storage-error").textContent = text(err);
        $("storage-error").hidden = false;
    } finally {
        storageBusy = false;
        $("storage-refresh").disabled = false;
    }
}

function renderStorage(st) {
    const folders = st.folders ?? [];
    $("storage-dir").textContent = st.outputDir;
    $("storage-total").textContent = bytes(st.total);
    $("storage-count").textContent = String(folders.length);
    $("storage-free").textContent = st.free >= 0 ? bytes(st.free) : "unknown";
    $("storage-none").hidden = folders.length > 0;
    const largest = Math.max(1, ...folders.map((f) => f.bytes));
    $("storage-list").innerHTML = folders.map((f) => {
        const initial = (f.title || "").trim().charAt(0).toUpperCase();
        const tile = `<span class="tile${f.cover ? " has-cover" : ""}" aria-hidden="true">${esc(initial)}${f.cover ? `<img src="${esc(f.cover)}" alt="" loading="lazy"/>` : ""}</span>`;
        const where = f.jobId ? "In your list" : "Not in your list";
        const del = f.busy
            ? `<button class="ghost danger" disabled title="Cancel the download first">${icon("trash")}Delete files</button>`
            : `<button class="ghost danger" data-do="delete" title="Delete this folder and everything in it">${icon("trash")}Delete files</button>`;
        return `<div class="store-row" data-folder="${esc(f.folder)}">${tile}` +
            `<div class="store-main"><h3 title="${esc(f.folder)}">${esc(f.title)}</h3>` +
            `<p class="meta"><span>${plural(f.videos, "video")}</span><span>${where}</span></p>` +
            `<div class="store-bar"><i style="width:${Math.max(1, Math.round((f.bytes / largest) * 100))}%"></i></div></div>` +
            `<span class="store-size">${bytes(f.bytes)}</span>` +
            `<div class="store-actions"><button data-do="open">${icon("folder-open")}Open</button>${del}</div></div>`;
    }).join("");
}

function wireStorage() {
    $("storage-refresh").addEventListener("click", refreshStorage);
    $("storage-list").addEventListener("error", (event) => {
        if (event.target.tagName === "IMG") {
            event.target.parentElement?.classList.remove("has-cover");
            event.target.remove();
        }
    }, true);
    $("storage-list").addEventListener("click", async (event) => {
        const button = event.target.closest("[data-do]");
        const row = button?.closest(".store-row");
        if (!row) return;
        const folder = row.dataset.folder;
        try {
            if (button.dataset.do === "open") {
                await Service.OpenLibraryFolder(folder, false);
                return;
            }
            const size = row.querySelector(".store-size").textContent;
            if (!confirm(`Delete the folder "${folder}" and everything in it (${size})? This can't be undone. If the class is in your list, it leaves the list too.`)) return;
            button.disabled = true;
            await Service.DeleteClassFiles(folder);
            await refreshStorage();
        } catch (err) {
            $("storage-error").textContent = text(err);
            $("storage-error").hidden = false;
            button.disabled = false;
        }
    });
}

// renderStats sums the list up above it, and next to "Classes" on the left.
function renderStats(jobs) {
    $("stats").hidden = jobs.length === 0;
    $("nav-count").hidden = jobs.length === 0;
    $("nav-count").textContent = String(jobs.length);
    $("stat-classes").textContent = String(jobs.length);
    $("stat-active").textContent = String(jobs.filter((j) => j.state === "running" || (j.state === "queued" && !j.waiting)).length);
    $("stat-done").textContent = String(jobs.filter((j) => j.state === "done").length);
    $("stat-lessons").textContent = String(jobs.reduce((n, j) => n + (j.lessonsDone || 0), 0));
}

function renderJob(job) {
    cards.get(job.id).key = "";
    renderJobs();
}

// followTheLessonOn scrolls a downloading class' list to the lesson that is
// on, and only that list: the page itself stays where the reader left it.
function followTheLessonOn(card) {
    const list = card.querySelector(".lessons");
    const on = list?.querySelector(".spinner");
    if (on) list.scrollTop = on.offsetTop - list.offsetTop - 12;
}

function cardHTML(job, draft) {
    const lessons = job.lessons ?? [];
    const pickable = PICKABLE.has(job.state) && lessons.length > 0;
    // A class with lessons folds them away under its title.
    const fold = lessons.length
        ? ` data-do="fold" data-k="fold" tabindex="0" role="button" aria-expanded="${job.collapsed ? "false" : "true"}" title="${job.collapsed ? "Show" : "Hide"} the lessons"`
        : "";
    const initial = (job.title || "").trim().charAt(0).toUpperCase();
    const cover = state.covers?.[job.id];
    const tile = `<span class="tile ${job.state}${cover ? " has-cover" : ""}" aria-hidden="true">${initial ? esc(initial) : icon("link-simple")}${cover ? `<img src="${esc(cover)}" alt="" loading="lazy" decoding="async"/>` : ""}</span>`;
    let h = `<header class="card-head">${tile}<div class="card-title"><h2${fold}>${esc(job.title || job.url)}<span class="pill ${job.state}${job.waiting ? " waiting" : ""}">${pillText(job)}</span>${job.newLessons ? `<span class="pill new">${plural(job.newLessons, "new lesson")}</span>` : ""}</h2>` +
        (job.title ? `<p class="meta" title="${esc(job.dir)}"><span>${esc(job.teacher)}</span><span>${plural(lessons.filter((l) => l.hasVideo).length, "lesson")}</span><span>${esc(job.duration)}</span></p>` : "") +
        `</div><div class="card-actions">${actionsHTML(job, draft, pickable)}</div></header>`;
    if (job.error) h += `<p class="job-error">${esc(job.error)}</p>`;
    if (job.state === "loading") h += `<p class="status"><span class="spinner"></span>Reading the class…</p>`;
    if (job.state === "queued" && job.waiting) h += `<p class="status">${icon("clock")}Waiting for the download hours. Starts at ${esc(job.opens)}.</p>`;
    else if (job.state === "queued") h += `<p class="status"><span class="spinner"></span>Waiting for the class before it…</p>`;
    if (job.checking) h += `<p class="status"><span class="spinner"></span>Looking for new lessons…</p>`;
    if (job.state === "paused") h += `<p class="status">${icon("pause")}Paused. Resume carries on from where it stopped.</p>`;
    if (job.state === "running") h += `<div class="progress"><div class="bar indeterminate"><i></i></div><div class="progress-nums"><span class="done-text"></span><span><span class="speed"></span> <span class="eta"></span></span></div></div>`;
    if (lessons.length && job.state !== "ready") h += summaryHTML(job);
    if (lessons.length) h += `<div class="lessons">${lessons.map((l) => lessonHTML(l, job, draft, pickable)).join("")}</div>`;
    if (pickable) h += pickerHTML(job, draft);
    if ((job.resources ?? []).length) h += resourcesHTML(job);
    return h;
}

const PILL = { loading: "Reading", ready: "Ready", queued: "Queued", running: "Downloading", paused: "Paused", done: "Finished", cancelled: "Stopped", failed: "Failed" };

// checkable says a class can be read again for new lessons: it was read,
// and nothing is on its way.
const checkable = (job) => !!job.title && !job.checking && ["done", "cancelled", "failed"].includes(job.state);

function pillText(job) {
    if (job.state === "running" && job.pausing) return "Pausing…";
    if (job.state === "queued" && job.waiting) return "Scheduled";
    return PILL[job.state];
}

function actionsHTML(job, draft, pickable) {
    const b = [];
    if (job.state === "queued" && job.waiting) {
        b.push(`<button class="primary" data-do="start-now" title="Download this class now, outside the download hours">${icon("play")}Start now anyway</button>`);
    }
    if (job.state === "paused") {
        b.push(`<button class="primary" data-do="resume">${icon("play")}Resume</button>`);
    }
    if (job.state === "queued" || job.state === "running") {
        const busy = job.cancelling || job.pausing;
        b.push(`<button data-do="pause"${busy ? " disabled" : ""}>${icon("pause")}${job.pausing ? "Pausing…" : "Pause"}</button>`);
    }
    if (job.state === "queued" || job.state === "running" || job.state === "paused") {
        b.push(`<button data-do="cancel"${job.cancelling ? " disabled" : ""} title="Stop, and throw away the part of a lesson that was on its way">${icon("stop")}${job.cancelling ? "Stopping…" : "Cancel"}</button>`);
    }
    if (pickable) {
        let label, disabled, retrying = false, secondary = "";
        if (noVideos()) {
            // ffmpeg saves the videos; without it a class still gets its resources.
            const resources = draft ? draft.resources : !job.selection.skipResources;
            label = resources ? "Download resources" : "Nothing to download without ffmpeg";
            disabled = !resources;
        } else {
            const n = toDownload(job, draft);
            const failed = failedLessons(job);
            // When all that is left is what failed, downloading is retrying.
            retrying = n > 0 && n === failed.length && failed.every((l) => isTicked(job, draft, l));
            label = n === 0 ? "Nothing left to download"
                : retrying ? `Retry ${plural(n, "failed lesson")}`
                    : job.state === "done" ? `Download ${plural(n, "more lesson")}`
                        : `Download ${plural(n, "lesson")}`;
            disabled = n === 0;
            if (failed.length && !retrying) {
                secondary = `<button data-do="retry-failed" title="Download again only the lessons that failed">${icon("arrow-clockwise")}Retry ${plural(failed.length, "failed lesson")}</button>`;
            }
        }
        b.push(`<button class="primary" data-do="download"${disabled ? " disabled" : ""}>${icon(retrying ? "arrow-clockwise" : "download-simple")}${label}</button>`);
        if (secondary) b.push(secondary);
    }
    if (!job.title && job.state === "failed") b.push(`<button class="primary" data-do="retry">${icon("arrow-clockwise")}Try again</button>`);
    if (job.lessons.some((l) => l.state === "done" || l.state === "exists") && job.dir) {
        b.push(`<button data-do="watch" title="Watch this class in the library">${icon("play")}Watch</button>`);
    }
    // The folder exists once a download has started in it.
    if (job.lessons.length && ["running", "paused", "done", "cancelled", "failed"].includes(job.state)) b.push(`<button data-do="folder">${icon("folder-open")}Open folder</button>`);
    if (checkable(job) || job.checking) {
        b.push(`<button class="ghost" data-do="check" title="Read the class again and tick the lessons added since"${job.checking ? " disabled" : ""}>${icon("magnifying-glass")}${job.checking ? "Looking…" : "New lessons?"}</button>`);
    }
    if (job.state !== "queued" && job.state !== "running" && !job.checking) b.push(`<button class="ghost" data-do="remove" title="Take this class off the list. Its files stay.">${icon("trash")}Remove</button>`);
    return b.join("");
}

function summaryHTML(job) {
    const videos = job.lessons.filter((l) => l.hasVideo).length;
    const parts = [`<strong>${job.lessonsDone}</strong> of ${videos} ${videos === 1 ? "lesson" : "lessons"} saved`];
    if (job.lessonsFailed) parts.push(`<span class="bad">${plural(job.lessonsFailed, "lesson")} failed</span>`);
    if (job.lessonsRemaining) parts.push(plural(job.lessonsRemaining, "lesson") + " not saved yet");
    if (job.resourcesFailed) parts.push(`<span class="bad">${plural(job.resourcesFailed, "resource")} failed</span>`);
    return `<p class="summary">${parts.join(" · ")}</p>`;
}

function lessonHTML(l, job, draft, pickable) {
    const number = String(l.number).padStart(2, "0") + ". ";
    const note = lessonNote(l);
    if (pickable) {
        const ticked = !noVideos() && isTicked(job, draft, l);
        const off = !canPick(l);
        // What won't be downloaded, by choice or because it can't be, is dimmed.
        return `<label class="lesson pick${ticked && !off ? "" : " off"}" data-lesson="${l.number}">` +
            `<input type="checkbox" class="tick" data-k="tick-${l.number}"${ticked ? " checked" : ""}${off ? " disabled" : ""}/>` +
            `<span class="lesson-main"><span class="lesson-title">${number}${esc(l.title)}</span>${note}</span>` +
            `<span class="lesson-dur">${esc(l.duration)}</span></label>`;
    }
    const mark = l.state === "done" || l.state === "exists" ? `<span class="mark ok">✓</span>`
        : l.state === "failed" || l.state === "novideo" ? `<span class="mark bad">✕</span>`
            : l.state === "downloading" ? `<span class="spinner"></span>`
                : `<span class="mark wait">·</span>`;
    const downloading = l.state === "downloading";
    return `<div class="lesson${l.state === "exists" || l.state === "novideo" ? " off" : ""}" data-lesson="${l.number}">${mark}` +
        `<span class="lesson-main"><span class="lesson-title">${number}${esc(l.title)}</span>${note}` +
        (downloading ? `<div class="bar mini indeterminate"><i></i></div><span class="lesson-note phase"></span>` : "") +
        `</span><span class="lesson-dur">${esc(l.duration)}</span></div>`;
}

function lessonNote(l) {
    switch (l.state) {
        case "exists": return `<span class="lesson-note ok">Already downloaded</span>`;
        case "novideo": return `<span class="lesson-note">No video in this lesson</span>`;
        case "done": return `<span class="lesson-note ok">Saved${l.resolution ? " · " + esc(l.resolution) : ""}</span>`;
        case "failed": return `<span class="lesson-note bad">${esc(l.error || "Failed")}</span>`;
    }
    if (l.new) return `<span class="lesson-note new">New since the class was saved</span>`;
    return "";
}

function pickerHTML(job, draft) {
    const sel = selection(job, draft);
    const wanted = (sel.quality || "").toLowerCase();
    const best = wanted === "" || wanted === "best";
    const names = (job.qualities ?? []).map((q) => q.name);
    if (!best && !names.some((n) => n.toLowerCase() === wanted)) names.unshift(sel.quality);
    const options = [`<option value=""${best ? " selected" : ""}>Best available</option>`];
    for (const name of names) {
        const offered = (job.qualities ?? []).find((q) => q.name === name);
        options.push(`<option value="${esc(name)}"${name.toLowerCase() === wanted ? " selected" : ""}>${esc(name)}${offered?.resolution ? " · " + esc(offered.resolution) : ""}</option>`);
    }
    const quality = noVideos()
        ? `<span class="muted">Videos stay off until ffmpeg is installed (see the note at the top).</span>`
        : `<span class="quality-field"><label for="quality-${job.id}">Quality</label><select id="quality-${job.id}" class="quality" data-k="quality">${options.join("")}</select></span>`;
    const ticks = noVideos() ? "" : `<button class="link" data-do="all">Tick all</button><button class="link" data-do="none">Untick all</button>`;
    return `<div class="picker">` + quality +
        `<label class="check"><input type="checkbox" class="resources" data-k="resources"${sel.skipResources ? "" : " checked"}/>Get the class resources (attachments, project guide)</label>` +
        ticks + `</div>`;
}

function resourcesHTML(job) {
    const line = (r) => {
        const how = r.state === "done" ? "saved" : r.state === "failed" ? esc(r.error || "failed") : "downloading…";
        return `<li class="${r.state === "done" ? "ok" : r.state === "failed" ? "bad" : ""}">${esc(r.name)}${r.size ? " · " + esc(r.size) : ""} · ${how}</li>`;
    };
    return `<div class="resources"><span class="resources-head">${icon("paperclip")}Resources</span><ul>${job.resources.map(line).join("")}</ul></div>`;
}

// ---------- what is ticked ----------
// Without ffmpeg no video can be saved, and a class gets its resources only.
const noVideos = () => !state.ffmpeg;

// Without a draft, the class downloads what the app has noted for it.
function isTicked(job, draft, lesson) {
    if (draft) return draft.ticks.has(lesson.number);
    return job.selection.lessons == null || job.selection.lessons.includes(lesson.number);
}

// A lesson can be ticked when it has a video that can be saved: what is
// saved is skipped by the download anyway. Saving needs ffmpeg.
const canSave = (lesson) => lesson.hasVideo && lesson.state !== "exists" && lesson.state !== "done";
const canPick = (lesson) => !noVideos() && canSave(lesson);

// failedLessons are the lessons whose last download failed and that can be
// downloaded again.
const failedLessons = (job) => job.lessons.filter((l) => l.state === "failed" && canPick(l));

function toDownload(job, draft) {
    return job.lessons.filter((l) => isTicked(job, draft, l) && canPick(l)).length;
}

function draftOf(job) {
    let draft = drafts.get(job.id);
    if (!draft) {
        draft = {
            ticks: new Set(job.lessons.filter((l) => isTicked(job, null, l) && canSave(l)).map((l) => l.number)),
            quality: job.selection.quality ?? "",
            resources: !job.selection.skipResources,
        };
        drafts.set(job.id, draft);
    }
    return draft;
}

function selection(job, draft) {
    const skipVideos = noVideos();
    // Without ffmpeg nothing can be ticked, so the lessons the app has noted
    // stay as they are for when it is installed.
    const lessons = skipVideos || !draft ? job.selection.lessons ?? null : [...draft.ticks].sort((a, b) => a - b);
    return {
        quality: draft ? draft.quality : job.selection.quality ?? "",
        lessons,
        skipVideos,
        skipResources: draft ? !draft.resources : !!job.selection.skipResources,
    };
}

// ---------- the numbers that change many times a second ----------
function showProgress(list) {
    if (!Array.isArray(list)) return;
    for (const p of list) {
        const card = cards.get(p.id)?.el;
        if (!card) continue;
        setBar(card.querySelector(".progress .bar"), p.bytesDone, p.bytesTotal);
        const known = p.bytesTotal >= 0;
        const shown = card.querySelector(".progress .done-text");
        if (shown) shown.textContent = known
            ? `${bytes(p.bytesDone)} of ${bytes(p.bytesTotal)} · ${Math.floor(100 * p.bytesDone / p.bytesTotal)}%`
            : bytes(p.bytesDone) + " so far";
        const speedEl = card.querySelector(".progress .speed");
        if (speedEl) speedEl.textContent = speed(p.speed);
        const etaEl = card.querySelector(".progress .eta");
        if (etaEl) etaEl.textContent = eta(p.eta);
        for (const l of p.lessons ?? []) {
            const row = card.querySelector(`.lesson[data-lesson="${l.number}"]`);
            if (!row) continue;
            setBar(row.querySelector(".bar"), l.bytesDone, l.bytesTotal);
            const phase = row.querySelector(".phase");
            if (phase) phase.textContent = l.phase === "merging" ? "Joining sound and picture…"
                : l.bytesTotal >= 0 ? `${bytes(l.bytesDone)} of ${bytes(l.bytesTotal)}` : "Starting…";
        }
    }
}

function setBar(bar, done, total) {
    if (!bar) return;
    const known = total >= 0 && total > 0;
    bar.classList.toggle("indeterminate", !known);
    bar.firstElementChild.style.width = known ? Math.min(100, 100 * done / total) + "%" : "0%";
}

// ---------- the log ----------
let logLines = [];
let logOpen = false;

function addLog(lines) {
    if (!Array.isArray(lines)) return;
    logLines.push(...lines);
    if (logLines.length > 400) logLines = logLines.slice(-400);
    $("log-count").textContent = String(logLines.length);
    $("log-count").hidden = logLines.length === 0;
    if (!logOpen) return;
    const el = $("log");
    const atEnd = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
    el.textContent = logText();
    if (atEnd) el.scrollTop = el.scrollHeight;
}

// The log as plain text: nothing a message says can become part of the page.
const logText = () => logLines.map((l) => `${l.time}  ${String(l.level).padEnd(5)}  ${l.text}`).join("\n");

// ---------- settings ----------
const copySettings = (s) => ({
    cookieFile: s.cookieFile ?? "",
    outputDir: s.outputDir ?? "",
    defaultQuality: s.defaultQuality ?? "",
    ffmpegPath: s.ffmpegPath ?? "",
    parallelVideos: s.parallelVideos ?? 2,
    parallelSegments: s.parallelSegments ?? 4,
    closeToTray: !!s.closeToTray,
    notify: !!s.notify,
    theme: s.theme ?? "",
    startWithWindows: !!s.startWithWindows,
    subtitles: !!s.subtitles,
    speedLimit: s.speedLimit ?? 0,
    schedule: !!s.schedule,
    scheduleStart: s.scheduleStart || "01:00",
    scheduleEnd: s.scheduleEnd || "07:00",
});

// The speed limit is kept in bytes a second and shown in MB/s.
const MB = 1024 * 1024;
const limitText = (bps) => (bps > 0 ? String(Math.round((bps / MB) * 100) / 100) : "");

function fillSettings() {
    const s = state.settings;
    $("s-cookies").value = s.cookieFile ?? "";
    $("s-output").value = s.outputDir ?? "";
    // What someone is typing is left alone.
    if (document.activeElement !== $("s-ffmpeg")) $("s-ffmpeg").value = s.ffmpegPath ?? "";
    if (document.activeElement !== $("s-videos")) $("s-videos").value = s.parallelVideos ?? "";
    if (document.activeElement !== $("s-segments")) $("s-segments").value = s.parallelSegments ?? "";
    $("s-tray").checked = !!s.closeToTray;
    $("s-notify").checked = !!s.notify;
    $("s-subtitles").checked = !!s.subtitles;
    if (document.activeElement !== $("s-limit")) $("s-limit").value = limitText(s.speedLimit);
    $("s-schedule").checked = !!s.schedule;
    if (document.activeElement !== $("s-schedule-start")) $("s-schedule-start").value = s.scheduleStart || "01:00";
    if (document.activeElement !== $("s-schedule-end")) $("s-schedule-end").value = s.scheduleEnd || "07:00";
    for (const id of ["s-schedule-start", "s-schedule-end"]) $(id).disabled = !s.schedule;
    $("s-autostart").checked = !!s.startWithWindows;
    for (const radio of document.querySelectorAll('input[name="theme"]')) radio.checked = radio.value === (s.theme ?? "");

    const expiry = $("s-signin-expiry");
    expiry.textContent = !s.cookieFile || state.cookiesProblem ? ""
        : state.signInWarning ? state.signInWarning.charAt(0).toUpperCase() + state.signInWarning.slice(1) + "."
            : state.signInExpires ? `By its dates, the sign-in lasts until ${state.signInExpires}.` : "";
    expiry.className = "help status" + (state.signInWarning ? " bad" : "");
    $("test-signin").disabled = !s.cookieFile || !!state.cookiesProblem;

    const ffmpeg = $("s-ffmpeg-status");
    ffmpeg.textContent = state.ffmpeg ? `Found: ${state.ffmpeg}` : "Not found. Videos can't be saved without it; classes get their resources only.";
    ffmpeg.className = "help status " + (state.ffmpeg ? "ok" : "bad");
}

async function change(fn) {
    try {
        await fn();
        $("settings-error").hidden = true;
    } catch (err) {
        $("settings-error").textContent = text(err);
        $("settings-error").hidden = false;
        fillSettings(); // back to what is saved
    }
}

const save = (patch) => () => change(() => Service.SaveSettings({ ...copySettings(state.settings), ...patch }));

// ---------- wiring ----------
function wireAdd() {
    $("add-form").addEventListener("submit", (event) => {
        event.preventDefault();
        addText($("url").value);
    });
    $("url").addEventListener("input", () => showError(""));
    // The box is one line, so a list pasted into it would lose its line
    // breaks and run together; a list is added as it is instead.
    $("url").addEventListener("paste", (event) => {
        const pasted = event.clipboardData?.getData("text") ?? "";
        if (pageSource(pasted)) {
            event.preventDefault();
            readSource(pasted);
            return;
        }
        if (addressCount(pasted) < 2) return;
        event.preventDefault();
        addText(pasted);
    });
}

// addressCount is about how many web addresses text holds: enough to tell
// one from several.
const addressCount = (text) => Math.max(
    (text.match(/https?:\/\//gi) ?? []).length,
    (text.match(/skillshare\.com\//gi) ?? []).length);

// teacherAddress is a teacher's profile: skillshare.com/en/user/<name>.
const teacherAddress = /skillshare\.com\/(?:[a-z]{2}(?:-[a-z]{2})?\/)?user\/[A-Za-z0-9_.-]+/i;

// addText adds the class, or the classes, whose addresses are in text. A
// teacher's profile lists its classes to pick from instead.
async function addText(raw) {
    const url = raw.trim();
    if (!url || adding) return;
    const many = addressCount(url) > 1;
    adding = true;
    $("add-button").disabled = true;
    $("add-button").textContent = "Reading…";
    showError("");
    try {
        if (many) {
            showNote(summarizeAdds(await Service.AddMany(url)));
        } else if (teacherAddress.test(url)) {
            try {
                showTeacher(await Service.FindTeacher(url));
            } catch (err) {
                if (!text(err).startsWith("Skillshare's bot protection")) throw err;
                showBlocked();
            }
        } else {
            await Service.Add(url);
        }
        $("url").value = "";
    } catch (err) {
        showError(text(err));
    } finally {
        adding = false;
        $("add-button").disabled = false;
        $("add-button").textContent = "Add class";
    }
}

// ---------- a teacher's classes ----------
// teacher is the profile being picked from, and picked the addresses of the
// classes ticked in it.
let teacher = null;
const picked = new Set();

function showTeacher(view) {
    if (!view.classes.length) {
        closeTeacher();
        showNote(`${view.name || "This teacher"} has no classes on their profile.`);
        return;
    }
    $("teacher-help").hidden = true;
    teacher = view;
    picked.clear();
    for (const c of view.classes) if (!c.inList) picked.add(c.url);
    const inList = view.classes.filter((c) => c.inList).length;
    $("teacher-name").textContent = `Classes by ${view.name || view.username}`;
    $("teacher-sum").innerHTML = `<span>${plural(view.classes.length, "class", "classes")} on the profile</span>` +
        (inList ? `<span>${inList} in your list already</span>` : "");
    let section = null;
    let h = "";
    for (const c of view.classes) {
        if (c.section !== section) {
            section = c.section;
            if (section) h += `<h3>${esc(section)}</h3>`;
        }
        const notes = [c.students && `${c.students} students`, c.inList && "In your list already"].filter(Boolean);
        h += `<label class="lesson pick${c.inList ? " off" : ""}">` +
            `<input type="checkbox" class="tick" data-url="${esc(c.url)}"${picked.has(c.url) ? " checked" : ""}${c.inList ? " disabled" : ""}/>` +
            `<span class="lesson-main"><span class="lesson-title">${esc(c.title)}</span>` +
            (notes.length ? `<span class="lesson-note">${esc(notes.join(" · "))}</span>` : "") +
            `</span><span class="lesson-dur">${esc(c.duration)}</span></label>`;
    }
    $("teacher-classes").innerHTML = h;
    $("teacher").hidden = false;
    countPicked();
    $("teacher").scrollIntoView({block: "nearest"});
}

function countPicked() {
    const n = picked.size;
    $("teacher-add").disabled = n === 0 || adding;
    $("teacher-add").textContent = n ? `Add ${plural(n, "class", "classes")}` : "Tick the classes to add";
    for (const box of $("teacher-classes").querySelectorAll(".tick")) {
        box.closest(".lesson").classList.toggle("off", !box.checked);
    }
}

// showBlocked explains how to get a profile past Skillshare's bot
// protection: the browser saves it, or its source is pasted.
function showBlocked() {
    closeTeacher();
    $("teacher-help").hidden = false;
    $("teacher-help").scrollIntoView({block: "nearest"});
}

// pageSource says whether pasted text is a profile page's source rather than
// addresses.
const pageSource = (pasted) => pasted.includes("SS.serverBootstrap");

// readSource lists the classes of a pasted page source.
async function readSource(source) {
    showError("");
    try {
        showTeacher(await Service.ReadTeacherPage(source));
        $("url").value = "";
    } catch (err) {
        showError(text(err));
    }
}

async function openSaved() {
    showError("");
    try {
        const view = await Service.PickTeacherPage();
        if (view) showTeacher(view);
    } catch (err) {
        showError(text(err));
    }
}

function closeTeacher() {
    teacher = null;
    picked.clear();
    $("teacher").hidden = true;
    $("teacher-classes").innerHTML = "";
}

// addPicked adds the ticked classes, as if their addresses were pasted.
async function addPicked() {
    if (!teacher || !picked.size || adding) return;
    const urls = [...picked];
    closeTeacher();
    adding = true;
    $("add-button").disabled = true;
    $("add-button").textContent = "Reading…";
    try {
        showNote(summarizeAdds(await Service.AddMany(urls.join("\n"))));
    } catch (err) {
        showError(text(err));
    } finally {
        adding = false;
        $("add-button").disabled = false;
        $("add-button").textContent = "Add class";
    }
}

function wireTeacher() {
    $("teacher-classes").addEventListener("change", (event) => {
        const box = event.target;
        if (!box.matches?.(".tick")) return;
        if (box.checked) picked.add(box.dataset.url);
        else picked.delete(box.dataset.url);
        countPicked();
    });
    const tickAll = (on) => () => {
        for (const box of $("teacher-classes").querySelectorAll(".tick:not(:disabled)")) {
            box.checked = on;
            if (on) picked.add(box.dataset.url);
            else picked.delete(box.dataset.url);
        }
        countPicked();
    };
    $("teacher-all").addEventListener("click", tickAll(true));
    $("teacher-none").addEventListener("click", tickAll(false));
    $("teacher-cancel").addEventListener("click", closeTeacher);
    $("teacher-open").addEventListener("click", openSaved);
    $("teacher-help-close").addEventListener("click", () => { $("teacher-help").hidden = true; });
    $("teacher-add").addEventListener("click", addPicked);
}

// addCopied adds what the tray's "Add copied address" found on the clipboard.
function addCopied(copied) {
    showView("classes");
    const text = String(copied ?? "").trim();
    if (!addressCount(text)) {
        showError("Copy the address of a class or a teacher's profile first, then choose Add copied address again.");
        return;
    }
    if (addressCount(text) > 1) return addText(text);
    $("url").value = text;
    $("add-form").requestSubmit();
}

// summarizeAdds says in a line or two what became of a pasted list.
function summarizeAdds(results) {
    const added = results.filter((r) => r.id && !r.error).length;
    const failedToRead = results.filter((r) => r.id && r.error).length;
    const duplicates = results.filter((r) => r.duplicate).length;
    const refused = results.filter((r) => !r.id && !r.duplicate);
    const parts = [added ? `Added ${plural(added, "class", "classes")}.` : "No class was added."];
    if (failedToRead) parts.push(`${plural(failedToRead, "class", "classes")} couldn't be read; see the card.`);
    if (duplicates) parts.push(`Skipped ${plural(duplicates, "address", "addresses")} already in the list.`);
    if (refused.length) {
        const named = refused.slice(0, 3).map((r) => `${r.url} (${r.error})`).join(", ");
        parts.push(`Not added: ${named}${refused.length > 3 ? ` and ${refused.length - 3} more` : ""}.`);
    }
    return parts.join(" ");
}

// checkAll looks for new lessons in every class, and says what it found.
async function checkAll() {
    const button = $("check-all");
    button.disabled = true;
    button.lastChild.textContent = "Looking…";
    try {
        showNote(summarizeChecks(await Service.CheckAll() ?? []));
    } finally {
        button.disabled = false;
        button.lastChild.textContent = "Check for new lessons";
    }
}

function summarizeChecks(results) {
    if (!results.length) return "There's no class to look at right now.";
    const found = results.reduce((n, r) => n + (r.new || 0), 0);
    const classes = results.filter((r) => r.new > 0).length;
    const failed = results.filter((r) => r.error).length;
    const parts = [found
        ? `Found ${plural(found, "new lesson")} in ${plural(classes, "class", "classes")}. They are ticked, ready to download.`
        : `No new lessons in ${plural(results.length - failed, "class", "classes")}.`];
    if (failed) parts.push(`${plural(failed, "class", "classes")} couldn't be read; see the card.`);
    return parts.join(" ");
}

// What the buttons in the banners and the empty state do.
const DOERS = {
    "pick-cookies": () => Service.PickCookiesFile(),
    "signin-help": () => {
        showView("settings");
        $("signin-howto").open = true;
        $("signin-howto").scrollIntoView({ block: "center" });
    },
    "pick-ffmpeg": () => Service.PickFFmpeg(),
    "ffmpeg-site": () => Service.OpenExternal(FFMPEG_SITE),
    release: () => Service.OpenExternal(state.update.url),
    "dismiss-update": async () => {
        dismissedUpdate = state.update.version;
        renderBanners();
    },
};

function wireBanners() {
    // The banners are redrawn whenever the state changes, so their buttons
    // are answered here rather than one by one.
    $("banners").addEventListener("click", async (event) => {
        const button = event.target.closest("[data-do]");
        const doer = button && DOERS[button.dataset.do];
        if (!doer) return;
        try {
            await doer();
        } catch (err) {
            showError(text(err));
        }
    });
    const act = async (what) => {
        try {
            await what();
        } catch (err) {
            showError(text(err));
        }
    };
    $("empty-cookies").addEventListener("click", () => act(DOERS["pick-cookies"]));
    $("clear-history").addEventListener("click", () => act(clearHistory));
    $("check-all").addEventListener("click", () => act(checkAll));
    $("pause-all").addEventListener("click", () => act(() => Service.PauseAll()));
    $("resume-all").addEventListener("click", () => act(() => Service.ResumeAll()));
    $("log-folder").addEventListener("click", () => act(() => Service.OpenLogFolder()));
}

async function download(job) {
    const draft = drafts.get(job.id) ?? null;
    if (draft && draft.ticks.size === 0 && !noVideos()) throw new Error("Tick at least one lesson.");
    // The app is told every time, even when nothing was ticked: whether the
    // videos are wanted follows from ffmpeg being there now, which may have
    // changed since the class last downloaded.
    await Service.Configure(job.id, selection(job, draft));
    drafts.delete(job.id);
    await Service.Start([job.id]);
}

// fold shows a class without its lessons, or with them again. The card is
// done at once; the app is told, so that it stays so when the window is drawn
// again and at the next start.
async function fold(job, card) {
    const collapsed = !card.classList.contains("collapsed");
    card.classList.toggle("collapsed", collapsed);
    const title = card.querySelector(".card-head h2");
    title.setAttribute("aria-expanded", String(!collapsed));
    title.title = (collapsed ? "Show" : "Hide") + " the lessons";
    await Service.SetCollapsed(job.id, collapsed);
}

// clearHistory takes every class off the list, once the user says so. The
// files that were downloaded stay.
async function clearHistory() {
    if (confirm("Take every class off the list? The files that were downloaded stay.")) await Service.ClearHistory();
}

function wireJobs() {
    const list = $("jobs");
    list.addEventListener("click", async (event) => {
        const button = event.target.closest("[data-do]");
        if (!button || button.disabled) return;
        const job = jobOf(button.closest(".card").dataset.id);
        try {
            switch (button.dataset.do) {
                case "download": await download(job); break;
                case "retry": await Service.Start([job.id]); break;
                case "retry-failed": {
                    const draft = draftOf(job);
                    draft.ticks = new Set(failedLessons(job).map((l) => l.number));
                    await download(job);
                    break;
                }
                case "cancel": await Service.Cancel([job.id]); break;
                case "pause": await Service.Pause([job.id]); break;
                case "resume": await Service.Start([job.id]); break;
                case "start-now": await Service.StartNow([job.id]); break;
                case "check": {
                    const [result] = await Service.CheckNew([job.id]);
                    if (result?.error) throw new Error(result.error);
                    showNote(result?.new ? `${job.title}: ${plural(result.new, "new lesson")}, ticked and ready to download.` : `${job.title}: no new lessons.`);
                    break;
                }
                case "remove": await Service.Remove([job.id]); break;
                case "folder": await Service.OpenFolder(job.id); break;
                case "watch": await openFolder(folderOf(job.dir)); break;
                case "fold": await fold(job, button.closest(".card")); break;
                case "all":
                case "none": {
                    const draft = draftOf(job);
                    draft.ticks = new Set();
                    if (button.dataset.do === "all") for (const l of job.lessons) if (canPick(l)) draft.ticks.add(l.number);
                    renderJob(job);
                }
            }
        } catch (err) {
            showError(text(err));
        }
    });
    // A title that has the keyboard folds with Enter and Space, as a button does.
    list.addEventListener("keydown", (event) => {
        if (event.key !== "Enter" && event.key !== " ") return;
        const title = event.target.closest('[data-do="fold"]');
        if (!title) return;
        event.preventDefault();
        title.click();
    });
    list.addEventListener("change", (event) => {
        const card = event.target.closest(".card");
        if (!card) return;
        const job = jobOf(card.dataset.id);
        const input = event.target;
        if (!input.classList.contains("tick") && !input.classList.contains("quality") && !input.classList.contains("resources")) return;
        const draft = draftOf(job);
        if (input.classList.contains("tick")) {
            const number = Number(input.closest(".lesson").dataset.lesson);
            if (input.checked) draft.ticks.add(number);
            else draft.ticks.delete(number);
        } else if (input.classList.contains("quality")) {
            draft.quality = input.value;
        } else {
            draft.resources = input.checked;
        }
        renderJob(job);
    });
}

// The pages, and the item of the rail each one lights up.
const VIEWS = { classes: "view-classes", library: "view-library", player: "view-player", storage: "view-storage", settings: "settings" };
const NAV_OF = { player: "library" };
const currentView = () => Object.keys(VIEWS).find((name) => !$(VIEWS[name]).hidden) ?? "classes";

// showView shows one page at a time. Asking for the page already shown takes
// it back to its top.
function showView(name) {
    const scroller = document.querySelector(".scroller");
    const current = currentView();
    if (name === current) {
        scroller.scrollTo({ top: 0, behavior: "smooth" });
        return;
    }
    if (current === "player") leavePlayer();
    if (name === "settings") {
        fillSettings();
        $("settings-error").hidden = true;
    }
    if (name === "library") refreshLibrary();
    if (name === "storage") refreshStorage();
    for (const [view, id] of Object.entries(VIEWS)) $(id).hidden = view !== name;
    document.querySelector(".main").classList.toggle("watching", name === "player");
    const lit = NAV_OF[name] ?? name;
    for (const item of document.querySelectorAll(".nav-item[data-view]")) {
        const on = item.dataset.view === lit;
        item.classList.toggle("active", on);
        if (on) item.setAttribute("aria-current", "page");
        else item.removeAttribute("aria-current");
    }
    scroller.scrollTop = 0;
}

function wireNav() {
    for (const item of document.querySelectorAll(".nav-item[data-view]")) {
        item.addEventListener("click", () => showView(item.dataset.view));
    }
    // Settings save as they change; Enter in a field has nothing to send.
    $("settings").addEventListener("submit", (event) => event.preventDefault());
}

function wireLog() {
    $("log-toggle").addEventListener("click", () => {
        logOpen = !logOpen;
        $("log").hidden = !logOpen;
        $("log-panel").hidden = !logOpen;
        $("log-toggle").classList.toggle("open", logOpen);
        $("log-toggle").setAttribute("aria-expanded", String(logOpen));
        $("log").textContent = logText();
        $("log").scrollTop = $("log").scrollHeight;
    });
}

function wireSettings() {
    $("pick-cookies").addEventListener("click", () => change(() => Service.PickCookiesFile()));
    $("test-signin").addEventListener("click", async () => {
        const button = $("test-signin"), out = $("signin-result");
        button.disabled = true;
        out.textContent = "Asking Skillshare…";
        out.className = "help status";
        try {
            out.textContent = await Service.TestSignIn();
            out.className = "help status ok";
        } catch (err) {
            const message = text(err);
            out.textContent = message.charAt(0).toUpperCase() + message.slice(1);
            out.className = "help status bad";
        } finally {
            button.disabled = false;
        }
    });
    $("pick-output").addEventListener("click", () => change(() => Service.PickOutputDir()));
    $("pick-ffmpeg").addEventListener("click", () => change(() => Service.PickFFmpeg()));
    $("clear-ffmpeg").addEventListener("click", save({ ffmpegPath: "" }));
    $("ffmpeg-link").addEventListener("click", () => Service.OpenExternal(FFMPEG_SITE).catch((err) => showError(text(err))));
    $("s-ffmpeg").addEventListener("change", (event) => save({ ffmpegPath: event.target.value.trim() })());
    $("s-videos").addEventListener("change", (event) => save({ parallelVideos: Number(event.target.value) })());
    $("s-segments").addEventListener("change", (event) => save({ parallelSegments: Number(event.target.value) })());
    $("s-tray").addEventListener("change", (event) => save({ closeToTray: event.target.checked })());
    $("s-notify").addEventListener("change", (event) => save({ notify: event.target.checked })());
    $("s-subtitles").addEventListener("change", (event) => save({ subtitles: event.target.checked })());
    $("s-autostart").addEventListener("change", (event) => save({ startWithWindows: event.target.checked })());
    $("s-limit").addEventListener("change", (event) => {
        const mb = Number(event.target.value.trim() || 0);
        if (!(mb >= 0)) return change(() => { throw new Error("The speed limit is a number of MB a second, or empty for none."); });
        save({ speedLimit: Math.round(mb * MB) })();
    });
    $("s-schedule").addEventListener("change", (event) => save({ schedule: event.target.checked })());
    $("s-schedule-start").addEventListener("change", (event) => event.target.value && save({ scheduleStart: event.target.value })());
    $("s-schedule-end").addEventListener("change", (event) => event.target.value && save({ scheduleEnd: event.target.value })());
    for (const radio of document.querySelectorAll('input[name="theme"]')) {
        radio.addEventListener("change", () => {
            applyTheme(radio.value); // at once, not when the app answers
            save({ theme: radio.value })();
        });
    }
    $("quit").addEventListener("click", async () => {
        if (state.busy && !confirm("Classes are still downloading. Stop them and quit?")) return;
        await Service.Quit();
    });
}

// ---------- the look ----------
// The page's look is "light" or "dark" on <html>. The setting can also be
// the system's (""), which follows Windows as it changes. The choice is kept
// in the page too, so the next start is drawn in it from the first frame
// (see the script at the top of index.html).
const systemLight = matchMedia("(prefers-color-scheme: light)");
let themeSetting = localStorage.getItem("theme") ?? "";

function applyTheme(setting) {
    themeSetting = setting;
    localStorage.setItem("theme", setting);
    const look = setting === "light" || setting === "dark" ? setting : systemLight.matches ? "light" : "dark";
    document.documentElement.dataset.theme = look;
}
systemLight.addEventListener("change", () => applyTheme(themeSetting));

// ---------- a class, shown on request ----------
// reveal shows the class whose notification was clicked.
function reveal(id) {
    showView("classes");
    const card = cards.get(id)?.el;
    if (!card) return;
    card.scrollIntoView({ block: "center", behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
    card.classList.remove("flash");
    void card.offsetWidth; // start the highlight again if it is already on
    card.classList.add("flash");
}

// ---------- keyboard ----------
// What a key does is also in the tooltip of the thing it does.
const typing = (el) => el instanceof HTMLElement && (el.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(el.tagName));

function wireKeys() {
    document.addEventListener("keydown", (event) => {
        // The activation form takes the keys while it is up.
        if (!$("gate").hidden) return;
        if (event.key === "Escape") {
            if (document.fullscreenElement) return; // the browser leaves full screen
            if (logOpen) $("log-toggle").click();
            else if ((teacher || !$("teacher-help").hidden) && currentView() === "classes") {
                closeTeacher();
                $("teacher-help").hidden = true;
            }
            else if (currentView() === "player") showView("library");
            else if (currentView() !== "classes") showView("classes");
            else return;
            event.preventDefault();
            return;
        }
        if (currentView() === "player" && playerKey(event)) return;
        if (!event.ctrlKey || event.altKey || event.shiftKey || event.metaKey) return;
        const key = event.key.toLowerCase();
        if (key === "l") {
            showView("classes");
            $("url").focus();
            $("url").select();
        } else if (key === ",") {
            showView("settings");
        } else if (key === "1") {
            showView("classes");
        } else if (key === "2") {
            showView("library");
        } else if (key === "3") {
            showView("storage");
        } else {
            return;
        }
        event.preventDefault();
    });
    // Ctrl+V with nothing to type in adds the class whose address was copied.
    document.addEventListener("paste", (event) => {
        if (!$("gate").hidden) return;
        if (typing(event.target) || typing(document.activeElement)) return;
        const pasted = event.clipboardData?.getData("text")?.trim();
        if (!pasted) return;
        event.preventDefault();
        showView("classes");
        if (pageSource(pasted)) return readSource(pasted);
        if (addressCount(pasted) > 1) return addText(pasted);
        $("url").value = pasted;
        $("add-form").requestSubmit();
    });
}

// ---------- start ----------
// Listening comes first, so that nothing the app says from now on is missed.
Events.On("state", guarded(showState));
Events.On("progress", guarded(showProgress));
Events.On("log", guarded(addLog));
Events.On("reveal", guarded(reveal));
// The tray's menu: a view to show, and copied text to add.
Events.On("view", guarded((view) => showView(view)));
Events.On("add", guarded(addCopied));

drawIcons();
wireAdd();
wireTeacher();
wireListTools();
wireStorage();
wireBanners();
wireJobs();
wireLog();
wireNav();
wireKeys();
wireLicense();
wireSettings();
wireLibrary({
    show: showView,
    changed: (classes) => {
        $("library-count").textContent = String(classes.length);
        $("library-count").hidden = classes.length === 0;
        $("library-path").textContent = state?.settings.outputDir ?? "";
    },
});

try {
    showState(await Service.State());
} catch (err) {
    showError("The app didn't answer: " + text(err));
}
