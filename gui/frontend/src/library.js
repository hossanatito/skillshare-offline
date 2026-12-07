// The library: the classes saved in the output folder, and a player for
// them. The app lists them (Service.Library) and serves their files under
// /media/<folder>/<file>; nothing here reads a path of its own.

import {Service} from "../bindings/github.com/hossanatito/skillshare-offline/gui";
import {icon} from "./icons.js";

const $ = (id) => document.getElementById(id);
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
const text = (err) => String(err?.message ?? err).replace(/^Error:\s*/, "");
const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;
const media = (folder, file) => `/media/${encodeURIComponent(folder)}/${encodeURIComponent(file)}`;

// How often, at most, the place in a lesson is saved while it plays.
const SAVE_EVERY = 5000;
const SPEEDS = [0.75, 1, 1.25, 1.5, 2];

let classes = [];        // what the app last listed
let current = null;      // the class being watched
let lesson = null;       // the lesson being watched
let lastSaved = 0;
let resumeAt = 0;        // where the lesson that is loading starts
let goView = () => {};   // shows a page of the app
let onChange = () => {}; // told when the library was read again

// ---------- what a class has come to ----------
const watchedCount = (c) => c.lessons.filter((l) => l.watched).length;

// upNext is the lesson to carry on with: the one left halfway, else the
// first one not watched, else the first.
function upNext(c) {
    return c.lessons.find((l) => !l.watched && l.position > 0)
        ?? c.lessons.find((l) => !l.watched)
        ?? c.lessons[0];
}

// started says whether anything of the class was watched.
const started = (c) => c.lessons.some((l) => l.watched || l.position > 0);

function clock(seconds) {
    if (!(seconds > 0)) return "";
    const s = Math.round(seconds);
    const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), r = s % 60;
    return (h ? h + ":" + String(m).padStart(2, "0") : m) + ":" + String(r).padStart(2, "0");
}

const number = (l) => (l.number ? String(l.number).padStart(2, "0") + ". " : "");

function coverHTML(c) {
    if (c.cover) return `<img src="${esc(media(c.folder, c.cover))}" alt="" loading="lazy" decoding="async"/>`;
    // No picture: the first letter, on a tint of its own.
    const hue = [...c.title].reduce((h, ch) => (h * 31 + ch.charCodeAt(0)) % 360, 7);
    return `<span class="cover-mark" style="--hue:${hue}">${esc((c.title || "?").trim().charAt(0).toUpperCase())}</span>`;
}

// ---------- the library page ----------
export async function refreshLibrary() {
    try {
        const listed = await Service.Library();
        classes = (listed ?? []).map((c) => ({ ...c, lessons: c.lessons ?? [] }));
        for (const c of classes) for (const l of c.lessons) l.subtitles ??= [];
        $("library-error").hidden = true;
    } catch (err) {
        $("library-error").textContent = "The library couldn't be read: " + text(err);
        $("library-error").hidden = false;
    }
    onChange(classes);
    renderLibrary();
    if (current) {
        // Keep watching the same class, with what the app says now.
        const again = classes.find((c) => c.folder === current.folder);
        if (again) {
            current = again;
            lesson = again.lessons.find((l) => l.file === lesson?.file) ?? lesson;
            renderLessons();
        }
    }
}

function renderLibrary() {
    const query = $("library-search").value.trim().toLowerCase();
    const shown = classes.filter((c) => !query || (c.title + " " + c.teacher).toLowerCase().includes(query));
    $("library-empty").hidden = classes.length > 0;
    $("library-none").hidden = !classes.length || shown.length > 0;
    $("library-search").closest(".search").hidden = classes.length === 0;

    // The class last left halfway, big, on top.
    const going = query ? null : classes.filter((c) => started(c) && watchedCount(c) < c.lessons.length)[0];
    $("library-continue").hidden = !going;
    if (going) {
        const next = upNext(going);
        const pct = Math.round((watchedCount(going) / going.lessons.length) * 100);
        $("library-continue").innerHTML =
            `<button class="continue-card" type="button" data-folder="${esc(going.folder)}">` +
            `<span class="cover">${coverHTML(going)}<span class="cover-play">${icon("play")}</span></span>` +
            `<span class="continue-text"><span class="kicker">Continue watching</span>` +
            `<span class="continue-title">${esc(going.title)}</span>` +
            `<span class="muted">${esc(number(next))}${esc(next.title)}${next.position > 0 ? " · from " + clock(next.position) : ""}</span>` +
            `<span class="bar"><i style="width:${pct}%"></i></span>` +
            `<span class="continue-nums">${watchedCount(going)} of ${plural(going.lessons.length, "lesson")} watched</span></span></button>`;
    }

    $("library-grid").innerHTML = shown.map((c) => {
        const watched = watchedCount(c);
        const pct = Math.round((watched / c.lessons.length) * 100);
        const done = watched === c.lessons.length;
        const note = done ? `<span class="ok">${icon("check")}Watched</span>`
            : started(c) ? `${watched} of ${c.lessons.length} watched`
                : plural(c.lessons.length, "lesson") + (c.missing ? ` · ${c.missing} not saved` : "");
        return `<button class="shelf-item" type="button" data-folder="${esc(c.folder)}">` +
            `<span class="cover">${coverHTML(c)}<span class="cover-play">${icon("play")}</span>` +
            (c.duration ? `<span class="cover-badge">${esc(c.duration)}</span>` : "") + `</span>` +
            `<span class="shelf-text"><span class="shelf-title">${esc(c.title)}</span>` +
            `<span class="muted">${esc(c.teacher || "Saved class")}</span>` +
            `<span class="shelf-foot"><span class="bar${started(c) ? "" : " quiet"}"><i style="width:${pct}%"></i></span>` +
            `<span class="shelf-note">${note}</span></span></span></button>`;
    }).join("");
}

// ---------- the player ----------
export function openClass(folder, file) {
    const c = classes.find((x) => x.folder === folder);
    if (!c) return false;
    current = c;
    goView("player");
    play(file ? c.lessons.find((l) => l.file === file) ?? upNext(c) : upNext(c), false);
    return true;
}

// openFolder plays a class by its folder, reading the library first when it
// isn't known yet (it was just downloaded).
export async function openFolder(folder) {
    if (!classes.some((c) => c.folder === folder)) await refreshLibrary();
    if (!openClass(folder)) throw new Error("Nothing of this class can be played yet.");
}

function play(next, autoplay) {
    if (!next) return;
    saveNow();
    lesson = next;
    const video = $("video");
    $("video-error").hidden = true;
    resumeAt = next.watched ? 0 : next.position || 0;
    video.innerHTML = next.subtitles.map((s, i) =>
        `<track kind="subtitles" src="${esc(media(current.folder, s.file))}" srclang="${esc(s.language || "und")}" label="${esc(trackLabel(s))}" data-i="${i}"/>`).join("");
    video.src = media(current.folder, next.file);
    video.playbackRate = speed();
    if (autoplay) video.play().catch(() => {});

    const at = current.lessons.indexOf(next);
    $("now-kicker").textContent = `Lesson ${next.number || at + 1} of ${current.lessons.length}`;
    $("player-title").textContent = next.title;
    $("player-sub").textContent = [current.title, current.teacher].filter(Boolean).join(" · ");
    $("prev").disabled = at <= 0;
    $("next").disabled = at >= current.lessons.length - 1;
    $("player-resources").hidden = !current.resources;
    fillSubtitles();
    renderLessons();
    renderMark();
}

function trackLabel(s) {
    if (!s.language) return "On";
    try {
        return new Intl.DisplayNames([navigator.language, "en"], { type: "language" }).of(s.language) ?? s.language;
    } catch {
        return s.language;
    }
}

function renderLessons() {
    if (!current) return;
    const watched = watchedCount(current);
    $("pane-count").textContent = `${watched} of ${current.lessons.length} watched`;
    $("pane-bar").style.width = Math.round((watched / current.lessons.length) * 100) + "%";
    $("player-lessons").innerHTML = current.lessons.map((l, i) => {
        const on = l === lesson;
        const len = l.seconds ? clock(l.seconds) : l.duration;
        const part = !l.watched && l.position > 0 && l.seconds ? Math.min(100, Math.round((l.position / l.seconds) * 100)) : 0;
        const mark = l.watched ? `<span class="mark ok">✓</span>`
            : on ? `<span class="mark now">${icon("play")}</span>`
                : `<span class="mark wait">${l.number || i + 1}</span>`;
        return `<li><button type="button" class="pl-item${on ? " on" : ""}${l.watched ? " seen" : ""}" data-i="${i}"${on ? ' aria-current="true"' : ""}>` +
            mark + `<span class="pl-main"><span class="pl-title">${esc(l.title)}</span>` +
            (part ? `<span class="bar mini"><i style="width:${part}%"></i></span>` : "") +
            `</span><span class="lesson-dur">${esc(len)}</span></button></li>`;
    }).join("");
    $("player-lessons").querySelector(".on")?.scrollIntoView({ block: "nearest" });
}

function renderMark() {
    const seen = !!lesson?.watched;
    $("mark").querySelector("span").textContent = seen ? "Watched" : "Mark as watched";
    $("mark").classList.toggle("seen", seen);
    $("mark").title = seen ? "Mark this lesson as not watched" : "Mark this lesson as watched";
}

// ---------- speed and subtitles, kept between lessons and starts ----------
function speed() {
    const s = Number(localStorage.getItem("speed"));
    return SPEEDS.includes(s) ? s : 1;
}

function setSpeed(s) {
    localStorage.setItem("speed", String(s));
    $("video").playbackRate = s;
    for (const radio of document.querySelectorAll('input[name="speed"]')) radio.checked = Number(radio.value) === s;
}

// The subtitles wanted: "" for none, or a language, or "on" for a track
// without one.
const wantedSubs = () => localStorage.getItem("subtitles") ?? "on";

function fillSubtitles() {
    const subs = lesson?.subtitles ?? [];
    const select = $("subtitles");
    select.innerHTML = `<option value="">Subtitles off</option>` +
        subs.map((s, i) => `<option value="${i}">${esc(trackLabel(s))}</option>`).join("");
    select.disabled = subs.length === 0;
    select.closest(".cc").title = subs.length ? "Subtitles (C turns them on and off)" : "This lesson has no subtitles";
    if (!subs.length) {
        select.options[0].textContent = "No subtitles";
        return;
    }
    const want = wantedSubs();
    let pick = "";
    if (want) {
        const i = subs.findIndex((s) => (s.language || "on") === want);
        pick = String(i >= 0 ? i : 0);
    }
    select.value = pick;
    showTrack(pick);
}

function showTrack(value) {
    const tracks = $("video").textTracks;
    for (let i = 0; i < tracks.length; i++) tracks[i].mode = String(i) === value ? "showing" : "disabled";
}

function chooseSubtitles(value) {
    const subs = lesson?.subtitles ?? [];
    const lang = value === "" ? "" : subs[Number(value)]?.language || "on";
    localStorage.setItem("subtitles", lang);
    if (lang) localStorage.setItem("lastSubtitles", lang); // what C turns back on
    $("subtitles").value = value;
    showTrack(value);
}

// ---------- the place in a lesson ----------
async function saveNow(ended = false) {
    const video = $("video");
    if (!current || !lesson || !(video.duration > 0)) return;
    lastSaved = Date.now();
    const at = ended ? video.duration : video.currentTime;
    const l = lesson, c = current;
    try {
        const w = await Service.SaveProgress(c.folder, l.file, at, video.duration);
        l.position = w.position;
        l.watched = l.watched || w.watched;
        if (!l.seconds) l.seconds = Math.round(video.duration);
        if (c === current) {
            renderLessons();
            if (l === lesson) renderMark();
        }
    } catch {
        // Not kept this time; the next save tries again.
    }
}

async function toggleWatched() {
    if (!lesson) return;
    const l = lesson, to = !l.watched;
    try {
        await Service.SetWatched(current.folder, l.file, to);
        l.watched = to;
        l.position = 0;
        renderLessons();
        renderMark();
    } catch (err) {
        $("video-error").textContent = text(err);
        $("video-error").hidden = false;
    }
}

function step(by) {
    if (!current) return;
    const at = current.lessons.indexOf(lesson) + by;
    if (at >= 0 && at < current.lessons.length) play(current.lessons[at], true);
}

export function leavePlayer() {
    const video = $("video");
    if (!video.paused) video.pause();
    saveNow();
}

function fullScreen() {
    const screen = $("video");
    if (document.fullscreenElement) document.exitFullscreen();
    else screen.requestFullscreen?.().catch(() => {});
}

// ---------- keys, while the player is shown ----------
export function playerKey(event) {
    const t = event.target;
    if (t instanceof HTMLElement && (["INPUT", "SELECT", "TEXTAREA"].includes(t.tagName) && t.type !== "radio")) return false;
    if (event.ctrlKey || event.altKey || event.metaKey) return false;
    const video = $("video");
    const seek = (by) => { video.currentTime = Math.max(0, Math.min(video.duration || 0, video.currentTime + by)); };
    switch (event.key) {
        case " ": case "k": case "K":
            if (t instanceof HTMLButtonElement && t !== video) return false; // Space presses a button
            if (video.paused) video.play().catch(() => {}); else video.pause();
            break;
        case "ArrowLeft": seek(-5); break;
        case "ArrowRight": seek(5); break;
        case "j": case "J": seek(-10); break;
        case "l": case "L": seek(10); break;
        case "f": case "F": fullScreen(); break;
        case "m": case "M": video.muted = !video.muted; break;
        case "n": case "N": step(1); break;
        case "p": case "P": step(-1); break;
        case "c": case "C": {
            const subs = lesson?.subtitles ?? [];
            if (!subs.length) return false;
            if ($("subtitles").value !== "") {
                chooseSubtitles("");
            } else {
                const last = subs.findIndex((s) => (s.language || "on") === localStorage.getItem("lastSubtitles"));
                chooseSubtitles(String(Math.max(0, last)));
            }
            break;
        }
        case "[": case "]": {
            const i = SPEEDS.indexOf(speed()) + (event.key === "]" ? 1 : -1);
            if (i >= 0 && i < SPEEDS.length) setSpeed(SPEEDS[i]);
            break;
        }
        default: return false;
    }
    event.preventDefault();
    return true;
}

// ---------- wiring ----------
export function wireLibrary({ show, changed }) {
    goView = show;
    onChange = changed;
    $("library-search").addEventListener("input", renderLibrary);
    $("library-to-classes").addEventListener("click", () => show("classes"));
    const open = (event) => {
        const item = event.target.closest("[data-folder]");
        if (item) openClass(item.dataset.folder);
    };
    $("library-grid").addEventListener("click", open);
    $("library-continue").addEventListener("click", open);

    $("player-back").addEventListener("click", () => show("library"));
    $("player-folder").addEventListener("click", () => Service.OpenLibraryFolder(current.folder, false).catch(showProblem));
    $("player-resources").addEventListener("click", () => Service.OpenLibraryFolder(current.folder, true).catch(showProblem));
    $("prev").addEventListener("click", () => step(-1));
    $("next").addEventListener("click", () => step(1));
    $("full").addEventListener("click", fullScreen);
    $("mark").addEventListener("click", toggleWatched);
    $("subtitles").addEventListener("change", (event) => chooseSubtitles(event.target.value));
    for (const radio of document.querySelectorAll('input[name="speed"]')) {
        radio.addEventListener("change", () => setSpeed(Number(radio.value)));
    }
    setSpeed(speed());
    $("player-lessons").addEventListener("click", (event) => {
        const item = event.target.closest("[data-i]");
        if (item) play(current.lessons[Number(item.dataset.i)], true);
    });

    const video = $("video");
    video.addEventListener("loadedmetadata", () => {
        if (resumeAt > 0 && resumeAt < video.duration - 1) video.currentTime = resumeAt;
        resumeAt = 0;
        video.playbackRate = speed();
        showTrack($("subtitles").value);
    });
    video.addEventListener("timeupdate", () => {
        if (!video.paused && Date.now() - lastSaved > SAVE_EVERY) saveNow();
    });
    video.addEventListener("pause", () => { if (!video.ended) saveNow(); });
    video.addEventListener("ended", async () => {
        await saveNow(true);
        // On to the next lesson, as a playlist does.
        const at = current.lessons.indexOf(lesson);
        if (at >= 0 && at < current.lessons.length - 1) play(current.lessons[at + 1], true);
    });
    video.addEventListener("ratechange", () => {
        if (SPEEDS.includes(video.playbackRate) && video.playbackRate !== speed()) setSpeed(video.playbackRate);
    });
    video.addEventListener("error", () => {
        if (!video.getAttribute("src")) return;
        $("video-error").textContent = "This video can't be played here. It may still be downloading, or it was moved. Open the folder to play it with another player.";
        $("video-error").hidden = false;
    });
    window.addEventListener("beforeunload", () => saveNow());
}

function showProblem(err) {
    $("video-error").textContent = text(err);
    $("video-error").hidden = false;
}

// For tests: the classes as the page last read them.
export const libraryClasses = () => classes;
