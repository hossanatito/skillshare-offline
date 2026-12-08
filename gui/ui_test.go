//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/app"
	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
	"github.com/hossanatito/skillshare-offline/internal/desktop"
	"github.com/hossanatito/skillshare-offline/internal/queue"
	"github.com/hossanatito/skillshare-offline/internal/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// TestPage opens the real window and checks what the page makes of what the
// app tells it. It needs a desktop to show the window on, so it only runs
// when asked: SKILLSHARE_UI_TEST=1. With SKILLSHARE_UI_SHOTS=<folder> it
// also saves a picture of each step.
func TestPage(t *testing.T) {
	if os.Getenv("SKILLSHARE_UI_TEST") == "" {
		t.Skip("opens a window on the desktop; run with SKILLSHARE_UI_TEST=1")
	}
	u := openUI(t)

	// The first look is the app's own: nothing in the list, the way a fresh
	// installation starts.
	t.Run("first run", func(t *testing.T) {
		got := u.object(t, `return {
			errors: window.__errors,
			cards: qa("#jobs .card").length, empty: !q("#empty").hidden, output: text(q("#empty-output")),
			banners: qa("#banners .banner p").map(text), version: text(q("#version"))}`)
		u.want(t, got, "errors", []any{}, "cards", float64(0), "empty", true, "version", "")
		u.want(t, got, "output", u.svc.settings.OutputDir)
		if banners, _ := got["banners"].([]any); len(banners) != 1 || !strings.Contains(banners[0].(string), "ffmpeg is missing") {
			t.Errorf("banners = %v, want only the one about ffmpeg", banners)
		}
	})

	t.Run("an address that is no class", func(t *testing.T) {
		u.shoot(t, "01-first-run")
		got := u.object(t, `
			q("#url").value = "https://example.com/";
			q("#add-form").requestSubmit();
			await new Promise((r) => setTimeout(r, 400));
			return {error: text(q("#add-error")), url: q("#url").value, button: text(q("#add-button"))}`)
		if err, _ := got["error"].(string); !strings.Contains(err, "invalid course URL") {
			t.Errorf("the page said %q, want that the address is no class", err)
		}
		u.want(t, got, "url", "https://example.com/", "button", "Add class")
	})

	// allDrawn is so once the page shows the made-up classes.
	const allDrawn = `qa("#jobs .card").length === 7 && !!q(".quality", card(1))`
	u.show(t, showcase(u.svc.settings), allDrawn)
	t.Run("a class in every state", func(t *testing.T) {
		u.shoot(t, "02-states-top")
		got := u.object(t, `return {
			errors: window.__errors,
			pills: qa("#jobs .card").map((c) => text(q(".pill", c))),
			titles: qa("#jobs .card h2").map((h) => h.firstChild.nodeValue),
			buttons: qa("#jobs .card").map(labels),
			one: {
				ticked: qa(".tick:checked", card(1)).length, off: qa(".tick:disabled", card(1)).length,
				lessons: qa(".lesson", card(1)).length, notes: qa(".lesson-note", card(1)).map(text),
				quality: q(".quality", card(1)).value,
				options: Array.from(q(".quality", card(1)).options).map((o) => o.textContent),
				resources: q(".resources", card(1)).checked},
			two: {
				summary: text(q(".summary", card(2))), marks: qa(".mark, .spinner", card(2)).map((m) => m.textContent),
				resources: qa(".resources li", card(2)).map(text)},
			three: {
				summary: text(q(".summary", card(3))), notes: qa(".lesson-note.bad", card(3)).map(text),
				resources: qa(".resources li", card(3)).map(text)},
			seven: {error: text(q(".job-error", card(7)))},
			banners: qa("#banners .banner p").map(text), empty: !q("#empty").hidden,
			version: text(q("#version"))}`)

		u.want(t, got, "pills", []any{"Ready", "Downloading", "Finished", "Stopped", "Queued", "Reading", "Failed"})
		u.want(t, got, "titles", []any{"Watercolor Basics", "Drawing From Scratch", "Procreate for Beginners", "Character Design", "Hand Lettering",
			"https://www.skillshare.com/en/classes/6", "https://www.skillshare.com/en/classes/7"})
		buttons, _ := got["buttons"].([]any)
		// A class whose lessons can be ticked also offers to tick them all.
		const ticks = "Tick all|Untick all"
		for i, want := range []string{
			"Download 3 lessons|Watch|Remove|" + ticks, "Pause|Cancel|Watch|Open folder", "Retry 1 failed lesson|Watch|Open folder|New lessons?|Remove|" + ticks,
			"Download 2 lessons|Watch|Open folder|New lessons?|Remove|" + ticks, "Pause|Cancel", "Remove", "Try again|Remove",
		} {
			if i >= len(buttons) {
				t.Fatalf("card %d is missing; there are %d", i+1, len(buttons))
			}
			var names []string
			for _, b := range buttons[i].([]any) {
				names = append(names, b.(string))
			}
			if strings.Join(names, "|") != want {
				t.Errorf("buttons of card %d = %q, want %q", i+1, names, want)
			}
		}
		one, _ := got["one"].(map[string]any)
		u.want(t, one, "ticked", float64(3), "off", float64(2), "lessons", float64(5), "quality", "720p", "resources", true)
		u.want(t, one, "notes", []any{"Already downloaded", "No video in this lesson"})
		u.want(t, one, "options", []any{"Best available", "1080p · 1920x1080", "720p · 1280x720", "360p · 640x360"})
		two, _ := got["two"].(map[string]any)
		u.want(t, two, "summary", "2 of 6 lessons saved · 4 lessons not saved yet")
		u.want(t, two, "marks", []any{"✓", "✓", "", "", "·", "·"})
		u.want(t, two, "resources", []any{"Project Guide · 48.2 KB · saved"})
		three, _ := got["three"].(map[string]any)
		u.want(t, three, "summary", "3 of 4 lessons saved · 1 lesson failed · 1 resource failed")
		u.want(t, three, "notes", []any{"segment 3: 503 Service Unavailable"})
		u.want(t, three, "resources", []any{"brushes.zip · 2.3 MB · 404 Not Found"})
		seven, _ := got["seven"].(map[string]any)
		u.want(t, seven, "error", "class not found (ID: 1234567)")
		u.want(t, got, "errors", []any{}, "empty", false, "version", "version v0.1.0")
		// ffmpeg is there in this state, so only the update is announced.
		if n := len(got["banners"].([]any)); n != 1 {
			t.Errorf("%d banners, want only the one about the update", n)
		}
	})

	t.Run("ticking lessons", func(t *testing.T) {
		got := u.object(t, `
			const c = card(1);
			const download = () => ({ticked: qa(".tick:checked", c).length, button: text(button(c, "download")), off: button(c, "download").disabled});
			q('.tick[data-k="tick-1"]', c).click();
			await settle();
			const afterUntick = download();
			button(c, "none").click();
			await settle();
			const afterNone = download();
			button(c, "all").click();
			await settle();
			return {afterUntick, afterNone, afterAll: download()}`)
		u.want(t, u.part(t, got, "afterUntick"), "ticked", float64(2), "button", "Download 2 lessons")
		u.want(t, u.part(t, got, "afterNone"), "ticked", float64(0), "button", "Nothing left to download", "off", true)
		u.want(t, u.part(t, got, "afterAll"), "ticked", float64(3), "button", "Download 3 lessons")
		u.shoot(t, "03-picking")

		// Downloading tells the app what to get. The made-up class isn't in
		// the app's list, so it says so, and the page passes it on.
		got = u.object(t, `
			const c = card(1);
			const select = q(".quality", c);
			select.value = "1080p";
			select.dispatchEvent(new Event("change", {bubbles: true}));
			await settle();
			button(c, "download").click();
			await new Promise((r) => setTimeout(r, 600));
			return {quality: q(".quality", c).value, error: text(q("#add-error"))}`)
		u.want(t, got, "quality", "1080p")
		if err, _ := got["error"].(string); !strings.Contains(err, "no longer in the list") {
			t.Errorf("the page said %q, want that the class is no longer in the list", err)
		}
	})

	t.Run("download progress", func(t *testing.T) {
		const known = `
			return {width: q(".progress .bar > i", card(2)).style.width, waiting: q(".progress .bar", card(2)).classList.contains("indeterminate"),
				done: text(q(".done-text", card(2))), speed: text(q(".speed", card(2))), eta: text(q(".eta", card(2))),
				phases: qa(".phase", card(2)).map(text), minis: qa(".mini > i", card(2)).map((i) => i.style.width)}`

		const shown = `text(q(".done-text", card(2))).indexOf("4.8 MB of 19.1 MB") === 0`
		u.emit(eventProgress, []queue.JobProgress{progressOf("2", 5_000_000, 20_000_000, 1_250_000, 12)})
		u.wait(t, shown)
		got := u.object(t, known)
		u.want(t, got, "width", "25%", "waiting", false, "done", "4.8 MB of 19.1 MB · 25%", "speed", "1.2 MB/s", "eta", "about 12 s left")
		u.want(t, got, "phases", []any{"2.9 MB of 7.6 MB", "Joining sound and picture…"})
		u.want(t, got, "minis", []any{"37.5%", "100%"})

		// Until the size of everything is known, the bar keeps moving without saying how far it is.
		u.emit(eventProgress, []queue.JobProgress{{ID: "2", BytesDone: 1_048_576, BytesTotal: -1, ETA: -1}})
		u.wait(t, `text(q(".eta", card(2))) === "estimating…"`)
		got = u.object(t, known)
		u.want(t, got, "waiting", true, "done", "1.0 MB so far", "speed", "", "eta", "estimating…")

		u.emit(eventProgress, []queue.JobProgress{progressOf("2", 5_000_000, 20_000_000, 1_250_000, 12)})
		u.wait(t, shown)
		u.scroll(t, 2)
		u.shoot(t, "04-downloading")
	})

	t.Run("stopping", func(t *testing.T) {
		st := showcase(u.svc.settings)
		st.Jobs[1].Cancelling = true
		u.show(t, st, `text(button(card(2), "cancel")) === "Stopping…"`)
		got := u.object(t, `return {buttons: labels(card(2)), pill: text(q(".pill", card(2)))}`)
		u.want(t, got, "buttons", []any{"Pause (off)", "Stopping… (off)", "Watch", "Open folder"}, "pill", "Downloading")
		u.scroll(t, 3)
		u.shoot(t, "05-finished-and-stopped")
	})

	t.Run("the log", func(t *testing.T) {
		u.emit(eventLog, []logLine{
			{"19:33:40", "info", "Fetching resources..."},
			{"19:33:40", "debug", "Downloading [1/6]: Materials"},
			{"19:33:41", "error", "[2] Download failed: segment 3: 503 Service Unavailable"},
		})
		u.wait(t, `text(q("#log-count")) === "3"`)
		got := u.object(t, `
			q("#log-toggle").click();
			return {open: !q("#log").hidden, expanded: q("#log-toggle").getAttribute("aria-expanded"),
				lines: q("#log").textContent.split("\n")}`)
		u.want(t, got, "open", true, "expanded", "true")
		u.want(t, got, "lines", []any{"19:33:40  info   Fetching resources...", "19:33:40  debug  Downloading [1/6]: Materials", "19:33:41  error  [2] Download failed: segment 3: 503 Service Unavailable"})
		u.shoot(t, "06-log")
		u.wait(t, `(q("#log-toggle").click(), q("#log").hidden)`)
	})

	t.Run("update notice", func(t *testing.T) {
		got := u.object(t, `
			const before = qa("#banners .banner").length;
			qa("#banners button").find((b) => b.dataset.do === "dismiss-update").click();
			return {before, after: qa("#banners .banner").length,
				said: qa("#banners .banner p").some((p) => p.textContent.includes("Version v0.2.0 is available."))}`)
		u.want(t, got, "before", float64(1), "after", float64(0), "said", false)
	})

	t.Run("settings", func(t *testing.T) {
		got := u.object(t, `
			q("#settings-open").click();
			await settle();
			return {open: !q("#settings").hidden, videos: q("#s-videos").value, segments: q("#s-segments").value,
				output: q("#s-output").value, cookies: q("#s-cookies").value,
				ffmpeg: text(q("#s-ffmpeg-status")), tray: q("#s-tray").checked}`)
		u.want(t, got, "open", true, "videos", "2", "segments", "4", "tray", true)
		u.want(t, got, "output", u.svc.settings.OutputDir, "cookies", u.svc.settings.CookieFile,
			"ffmpeg", `Found: C:\tools\ffmpeg.exe`)
		u.shoot(t, "07-settings")
		u.object(t, `q("#nav-classes").click(); return {}`)
	})

	t.Run("what comes from outside stays text", func(t *testing.T) {
		const hostile = `<img src=x onerror="window.__pwned=1">`
		st := showcase(u.svc.settings)
		st.Jobs[0].Lessons[0].Title = hostile
		st.Jobs[0].Teacher = `<script>window.__pwned=2</script>`
		u.show(t, st, `qa(".lesson-title", card(1))[0].textContent.includes("img src=x")`)
		got := u.object(t, `return {
			images: qa("#jobs .lessons img, #jobs .meta img, #jobs h2 img").length, scripts: qa("#jobs script").length, pwned: window.__pwned || 0,
			shown: qa(".lesson-title", card(1))[0].textContent.slice(4),
			teacher: text(q(".meta", card(1)))}`)
		u.want(t, got, "images", float64(0), "scripts", float64(0), "pwned", float64(0), "shown", hostile)
		u.want(t, got, "teacher", `by <script>window.__pwned=2</script> · 4 lessons · 1h 2m`)
	})

	// ffmpeg saves the videos. Without it a class still gets its resources.
	t.Run("without ffmpeg only the resources download", func(t *testing.T) {
		svc := u.svc
		// How a class looks then: nothing to tick, no quality to pick.
		st := showcase(svc.settings)
		st.Ffmpeg = ""
		u.show(t, st, `!q("select.quality", card(1))`)
		got := u.object(t, `
			const c = card(1);
			const download = () => ({button: text(button(c, "download")), off: button(c, "download").disabled});
			const withResources = download();
			q(".resources", c).click();
			const withoutResources = download();
			q(".resources", c).click();
			return {withResources, withoutResources,
				ticked: qa(".tick:checked", c).length, off: qa(".tick:disabled", c).length,
				note: text(q(".picker .muted", c)), buttons: labels(c), quality: !!q("select.quality", c),
				banners: qa("#banners .banner p").map(text), errors: window.__errors}`)
		u.want(t, u.part(t, got, "withResources"), "button", "Download resources", "off", false)
		u.want(t, u.part(t, got, "withoutResources"), "button", "Nothing to download without ffmpeg", "off", true)
		u.want(t, got, "ticked", float64(0), "off", float64(5), "quality", false)
		u.want(t, got, "note", "Videos stay off until ffmpeg is installed (see the note at the top).")
		u.want(t, got, "buttons", []any{"Download resources", "Remove"}, "errors", []any{})
		// The update was dismissed by an earlier step; what is left says why
		// there are no videos.
		banners := got["banners"].([]any)
		if len(banners) != 1 || !strings.Contains(banners[0].(string), "ffmpeg is missing") {
			t.Errorf("banners = %v, want only the one about ffmpeg", banners)
		}
		u.shoot(t, "08-without-ffmpeg")

		// What the page tells the app, for a class that is really in its list.
		runs := make(chan app.Options, 1)
		svc.queue = queue.New(queue.Deps{
			Load: func(context.Context, string, string) (*app.Class, []cloudflare.Resolution, error) {
				return &app.Class{ID: 43, Title: "Made up", Teacher: "Nobody", Dir: t.TempDir(), Lessons: []app.Lesson{
					{Number: 1, Title: "One", HasVideo: true},
					{Number: 2, Title: "Two", HasVideo: true},
					{Number: 3, Title: "Already there", HasVideo: true, Exists: true},
				}}, nil, nil
			},
			Run: func(_ context.Context, _ *app.Class, o app.Options, _ app.Reporter) (app.Result, error) {
				runs <- o
				return app.Result{}, nil
			},
			// As in the app: a change is passed on to the page.
		}, queue.Hooks{Changed: func() { svc.dirty.Store(true) }})
		defer func() { svc.queue = svc.newQueue() }()
		if _, err := svc.Add("https://www.skillshare.com/en/classes/made-up/43"); err != nil {
			t.Fatal(err)
		}
		// The page hears of the class from the app, as in the app itself.
		u.wait(t, `qa("#jobs .card").length === 1 && text(button(card(1), "download")) === "Download resources"`)
		said := u.object(t, `return {error: text(q("#add-error"))}`)["error"]
		u.object(t, `button(card(1), "download").click(); return {}`)
		var o app.Options
		select {
		case o = <-runs:
		case <-time.After(10 * time.Second):
			t.Fatal("pressing Download resources didn't start the class")
		}
		// The lessons of the class, minus the one that is there already.
		if !o.SkipVideos || !slices.Equal(o.Lessons, []int{1, 2}) || o.SkipResources {
			t.Errorf("the run was asked for %+v, want its resources and no video", o)
		}
		// Nothing went wrong on the way.
		after := u.object(t, `return {error: text(q("#add-error")), errors: window.__errors}`)
		u.want(t, after, "errors", []any{})
		if after["error"] != said {
			t.Errorf("the page said %v, want nothing new", after["error"])
		}
	})

	// A class whose title folds its lessons away, in the app's own list so
	// that the page can tell the app about it.
	func() {
		svc := u.svc
		dir := t.TempDir()
		saved := filepath.Join(dir, "01. One.mp4")
		if err := os.WriteFile(saved, []byte("a saved lesson"), 0o600); err != nil {
			t.Fatal(err)
		}
		st := showcase(svc.settings)
		st.Jobs, st.Busy, st.Update = nil, false, nil
		u.show(t, st, `qa("#jobs .card").length === 0 && !q("#empty").hidden`)
		// With nothing in the list there is no history to clear.
		if got := u.object(t, `return {off: q("#clear-history").disabled}`); got["off"] != true {
			t.Errorf("Clear history can be pressed with an empty list")
		}
		svc.queue = queue.New(queue.Deps{
			Load: func(context.Context, string, string) (*app.Class, []cloudflare.Resolution, error) {
				return &app.Class{ID: 42, Title: "Watercolor Basics", Teacher: "Ada Lovelace", Dir: dir, Lessons: []app.Lesson{
					{Number: 1, Title: "One", HasVideo: true},
					{Number: 2, Title: "Two", HasVideo: true},
				}}, nil, nil
			},
			Run: func(context.Context, *app.Class, app.Options, app.Reporter) (app.Result, error) {
				return app.Result{}, nil
			},
			// As in the app: a change is passed on to the page.
		}, queue.Hooks{Changed: func() { svc.dirty.Store(true) }})
		defer func() { svc.queue = svc.newQueue() }()
		if _, err := svc.Add("https://www.skillshare.com/en/classes/made-up/42"); err != nil {
			t.Fatal(err)
		}
		u.wait(t, `qa("#jobs .card").length === 1 && qa(".lesson", card(1)).length === 2`)
		// An earlier step had something to say; nothing new is to be said here.
		said := u.object(t, `return {said: text(q("#add-error"))}`)["said"]

		t.Run("folding a class", func(t *testing.T) {
			// How the card shows, now and after the page is drawn again.
			const looks = `
				const c = card(1);
				const title = q(".card-head h2", c);
				return {folded: c.classList.contains("collapsed"), expanded: title.getAttribute("aria-expanded"), tip: title.title,
					lessons: q(".lessons", c).getClientRects().length > 0, picker: !!q(".picker", c) && q(".picker", c).getClientRects().length > 0,
					buttons: labels(c), off: q("#clear-history").disabled}`
			got := u.object(t, looks)
			u.want(t, got, "folded", false, "expanded", "true", "tip", "Hide the lessons", "lessons", true, "picker", true, "off", false)
			buttons := got["buttons"]
			if offered, _ := buttons.([]any); len(offered) == 0 {
				t.Fatalf("the class offers nothing to do: %v", buttons)
			}

			// A click on the title folds the lessons away. The app is told,
			// and what it sends back shows the class folded too.
			u.object(t, `q(".card-head h2", card(1)).click(); return {}`)
			u.wait(t, `card(1).classList.contains("collapsed") && q(".card-head h2", card(1)).getAttribute("aria-expanded") === "false"`)
			u.until(t, func() bool {
				views := u.svc.queue.Views()
				return len(views) == 1 && views[0].Collapsed
			})
			got = u.object(t, looks)
			u.want(t, got, "folded", true, "expanded", "false", "tip", "Show the lessons", "lessons", false, "picker", false)
			// What can be done with the class is the same as before.
			if fmt.Sprint(got["buttons"]) != fmt.Sprint(buttons) {
				t.Errorf("folded, the class offers %v; unfolded it offered %v", got["buttons"], buttons)
			}
			u.shoot(t, "10-folded")

			// Enter on the title, as on a button, shows the lessons again.
			u.object(t, `
				const title = q(".card-head h2", card(1));
				title.focus();
				title.dispatchEvent(new KeyboardEvent("keydown", {key: "Enter", bubbles: true}));
				return {}`)
			u.wait(t, `!card(1).classList.contains("collapsed") && q(".card-head h2", card(1)).getAttribute("aria-expanded") === "true" &&
				q(".lessons", card(1)).getClientRects().length > 0`)
			u.until(t, func() bool { return !u.svc.queue.Views()[0].Collapsed })
			got = u.object(t, `return {said: text(q("#add-error")), errors: window.__errors}`)
			u.want(t, got, "errors", []any{})
			if got["said"] != said {
				t.Errorf("the page said %v, want nothing new", got["said"])
			}
		})

		t.Run("clearing the history", func(t *testing.T) {
			// It asks first, and a no leaves the list alone.
			got := u.object(t, `
				window.__confirm = window.confirm;
				window.confirm = () => false;
				q("#clear-history").click();
				await new Promise((r) => setTimeout(r, 300));
				return {cards: qa("#jobs .card").length, said: text(q("#add-error"))}`)
			u.want(t, got, "cards", float64(1))
			if got["said"] != said {
				t.Errorf("the page said %v, want nothing new", got["said"])
			}

			got = u.object(t, `
				window.confirm = (question) => { window.__asked = question; return true; };
				q("#clear-history").click();
				return {asked: window.__asked}`)
			u.want(t, got, "asked", "Take every class off the list? The files that were downloaded stay.")
			u.wait(t, `qa("#jobs .card").length === 0 && !q("#empty").hidden && q("#clear-history").disabled`)
			u.until(t, func() bool { return len(u.svc.queue.Views()) == 0 })
			// The list is what goes; the folder stays as it was.
			if _, err := os.Stat(saved); err != nil {
				t.Errorf("clearing the list touched a saved lesson: %v", err)
			}
			got = u.object(t, `window.confirm = window.__confirm; return {said: text(q("#add-error")), errors: window.__errors}`)
			u.want(t, got, "errors", []any{})
			if got["said"] != said {
				t.Errorf("the page said %v, want nothing new", got["said"])
			}
			u.shoot(t, "11-history-cleared")
		})

		t.Run("the list comes back", func(t *testing.T) {
			// What the run before left, as the file has it.
			path := filepath.Join(t.TempDir(), "history.json")
			svc.historyFile = path
			defer func() { svc.historyFile = "" }()
			if err := writeHistory(path, queue.Saved{Jobs: []queue.JobView{aKeptClass}}); err != nil {
				t.Fatal(err)
			}

			svc.restoreHistory()
			svc.dirty.Store(true)
			u.wait(t, `qa("#jobs .card").length === 1 && text(q(".pill", card(1))) === "Finished"`)
			// The class is as it was left, down to being folded.
			got := u.object(t, `
				const c = card(1);
				return {title: q(".card-head h2", c).firstChild.nodeValue, folded: c.classList.contains("collapsed"),
					expanded: q(".card-head h2", c).getAttribute("aria-expanded"), lessons: qa(".lesson", c).length,
					notes: qa(".lesson-note", c).map(text), resources: qa(".resources li", c).map(text),
					has: ["Open folder", "Remove"].every((n) => labels(c).includes(n)), off: q("#clear-history").disabled,
					errors: window.__errors}`)
			u.want(t, got, "title", "Watercolor Basics", "folded", true, "expanded", "false", "lessons", float64(2))
			u.want(t, got, "notes", []any{"Saved · 1280x720", "Already downloaded"}, "resources", []any{"Project Guide · 48.2 KB · saved"})
			u.want(t, got, "has", true, "off", false, "errors", []any{})
			u.shoot(t, "12-list-back")
			// Its title unfolds it as for any other class.
			u.object(t, `q(".card-head h2", card(1)).click(); return {}`)
			u.wait(t, `!card(1).classList.contains("collapsed") && q(".lessons", card(1)).getClientRects().length > 0`)

			// That the list is cleared is kept as well.
			u.object(t, `window.confirm = () => true; q("#clear-history").click(); return {}`)
			u.wait(t, `qa("#jobs .card").length === 0 && q("#clear-history").disabled`)
			u.until(t, func() bool { return len(svc.queue.Views()) == 0 })
			svc.saveHistory()
			if kept, err := readHistory(path); err != nil || len(kept.Jobs) != 0 {
				t.Errorf("what is kept after the list was cleared: %+v, %v; want an empty list", kept, err)
			}
			u.object(t, `window.confirm = window.__confirm; return {}`)
		})
	}()

	t.Run("back to empty", func(t *testing.T) {
		st := showcase(u.svc.settings)
		st.Jobs, st.Busy, st.Update = nil, false, nil
		u.show(t, st, `qa("#jobs .card").length === 0 && !q("#empty").hidden`)
		got := u.object(t, `return {cards: qa("#jobs .card").length, empty: !q("#empty").hidden}`)
		u.want(t, got, "cards", float64(0), "empty", true)
	})

	if os.Getenv("SKILLSHARE_UI_NETWORK") != "" {
		// With the real site: the made-up cookies are refused there, and
		// what it says reaches the page.
		t.Run("the real site", func(t *testing.T) {
			u.object(t, `q("#url").value = "https://www.skillshare.com/en/classes/made-up/1234567"; q("#add-form").requestSubmit(); return {}`)
			u.waitUpTo(t, 60*time.Second, `text(q("#add-button")) === "Add class" && qa("#jobs .card").length === 1`)
			u.shoot(t, "09-real-site")
			got := u.object(t, `return {errors: window.__errors, pill: text(q(".pill")), error: text(q(".job-error")), said: text(q("#add-error")), button: text(q("#add-button"))}`)
			t.Logf("the site said: %v", got)
			u.want(t, got, "errors", []any{}, "pill", "Failed", "button", "Add class")
		})
	}

	// Last, because it ends the app.
	t.Run("closing the window", func(t *testing.T) {
		svc := u.svc
		// A class that stays on its way until the test says otherwise.
		var runReturned atomic.Bool
		endless := func() *queue.Queue {
			return queue.New(queue.Deps{
				Load: func(context.Context, string, string) (*app.Class, []cloudflare.Resolution, error) {
					return &app.Class{ID: 42, Title: "Made up", Teacher: "Nobody", Dir: t.TempDir(),
						Lessons: []app.Lesson{{Number: 1, Title: "One", HasVideo: true}}}, nil, nil
				},
				Run: func(ctx context.Context, _ *app.Class, _ app.Options, _ app.Reporter) (app.Result, error) {
					<-ctx.Done()
					runReturned.Store(true)
					return app.Result{}, ctx.Err()
				},
			}, queue.Hooks{})
		}
		startOne := func() string {
			t.Helper()
			svc.queue = endless()
			view, err := svc.Add("https://www.skillshare.com/en/classes/made-up/42")
			if err != nil {
				t.Fatal(err)
			}
			if err := svc.Start([]string{view.ID}); err != nil {
				t.Fatal(err)
			}
			u.until(t, svc.queue.Busy)
			return view.ID
		}
		id := startOne()

		// While the class is on its way, closing the window only hides it.
		if svc.canClose() {
			t.Fatal("the window may close although a class is on its way and close-to-tray is on")
		}
		svc.window.Close()
		u.until(t, func() bool { return !svc.window.IsVisible() })
		select {
		case <-u.closed:
			t.Fatal("the app closed although a class was on its way")
		default:
		}

		// With nothing on its way, the window may close again.
		svc.Cancel([]string{id})
		u.until(t, func() bool { return !svc.queue.Busy() })
		if !svc.canClose() {
			t.Fatal("the window may not close although nothing is on its way")
		}
		svc.showWindow()
		u.until(t, func() bool { return svc.window.IsVisible() })

		// Quitting, as from the tray's menu, while a class is on its way waits
		// for it to stop before the app ends.
		runReturned.Store(false)
		startOne()
		svc.Quit()
		select {
		case <-u.closed:
		case <-time.After(15 * time.Second):
			t.Fatal("the app didn't quit")
		}
		if !runReturned.Load() {
			t.Fatal("the app ended before the download stopped")
		}
		if u.err != nil {
			t.Fatalf("the app ended with %v", u.err)
		}
	})
}

// until polls a condition of the app itself, not of the page.
func (u *ui) until(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("the app never got there")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// helpers are what the page scripts lean on.
const helpers = `
	const q = (s, r) => (r || document).querySelector(s);
	const qa = (s, r) => Array.from((r || document).querySelectorAll(s));
	const text = (el) => el ? el.textContent.replace(/\s+/g, " ").trim() : "";
	const card = (n) => q("#jobs .card:nth-child(" + n + ")");
	const labels = (c) => qa("button", c).map((b) => text(b) + (b.disabled ? " (off)" : ""));
	const button = (c, name) => qa("button", c).find((b) => b.dataset.do === name);
	const settle = () => new Promise((r) => setTimeout(r, 0));
`

// ui is the app with its window, opened by a test so that the page can be
// read and driven.
type ui struct {
	svc     *Service
	app     *application.App
	reports chan string
	closed  chan struct{} // the app's run is over
	err     error         // how it ended
}

const testTitle = "Skillshare Offline test"

// openUI starts the app on made-up settings and returns once the page is up.
// The settings are the service's own copy: nothing is read from or written
// to the user's files.
func openUI(t *testing.T) *ui {
	t.Helper()
	dir := t.TempDir()
	cookies := filepath.Join(dir, "cookies.txt")
	if err := os.WriteFile(cookies, []byte(".skillshare.com\tTRUE\t/\tTRUE\t0\tPHPSESSID\tmade-up\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	svc := &Service{appDir: dir}
	st := settings.Default()
	st.CookieFile = cookies
	st.OutputDir = `C:\Users\sam\Videos\Skillshare`
	st.DefaultQuality = "720p"
	// One that isn't there, so that the test doesn't depend on whether this
	// machine has ffmpeg.
	st.FFmpegPath = filepath.Join(dir, "no-ffmpeg-here.exe")
	svc.settings = st
	svc.queue = svc.newQueue()

	u := &ui{svc: svc, reports: make(chan string, 64)}
	assets := application.AssetFileServerFS(assets)
	registerAppMethodIDs()
	u.app = application.New(application.Options{
		Name:     "Skillshare Offline",
		Services: []application.Service{application.NewService(svc)},
		Assets: application.AssetOptions{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// How the page reports back to the test.
			if r.URL.Path == "/__report" {
				body, _ := io.ReadAll(r.Body)
				u.reports <- string(body)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			assets.ServeHTTP(w, r)
		})},
	})
	svc.attach(u.app, u.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: testTitle, Width: 1040, Height: 720,
	}))
	// As in the app: a close that would stop classes on their way hides the
	// window instead.
	svc.window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		hideWhileBusy(svc, svc.window, event)
	})

	u.closed = make(chan struct{})
	go func() {
		// WebView2 needs COM on the thread it is made on. In the app that is
		// the main thread, which the webview package readies when it loads; a
		// test's goroutine has to do it itself.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		coInitializeEx.Call(0, coinitApartmentThreaded)
		u.err = u.app.Run()
		close(u.closed)
	}()
	t.Cleanup(func() {
		select {
		case <-u.closed: // the test closed the app itself
		default:
			u.app.Quit()
		}
		select {
		case <-u.closed:
			if u.err != nil {
				t.Errorf("the app ended with %v", u.err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the app didn't close")
		}
	})

	// As in the app: what changes reaches the page through the publisher.
	stopped := make(chan struct{})
	t.Cleanup(func() { close(stopped) })
	go svc.publish(stopped)

	deadline := time.Now().Add(30 * time.Second)
	for !svc.pageReady.Load() && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !svc.pageReady.Load() {
		t.Fatal("the page never asked for its state")
	}
	// Keep what the page fails at: an error in an event handler would
	// otherwise be lost in the window.
	u.object(t, `
		window.__errors = [];
		window.addEventListener("error", (e) => window.__errors.push(String(e.message || e.error)));
		window.addEventListener("unhandledrejection", (e) => window.__errors.push(String(e.reason)));
		return {}`)
	// The page asks for its state a moment before it has drawn it.
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		got := u.object(t, `return {empty: !q("#empty").hidden, errors: window.__errors}`)
		if got["empty"] == true {
			return u
		}
		if errs, _ := got["errors"].([]any); len(errs) > 0 {
			return u
		}
		time.Sleep(100 * time.Millisecond)
	}
	return u
}

// registerAppMethodIDs gives the service's methods the numbers the page
// knows them by. The generator derives them from "main.Service.<Method>";
// in a test the package has another name, so they would come out different
// and the page would be calling strangers.
func registerAppMethodIDs() {
	id := func(method string) uint32 {
		h := fnv.New32a()
		_, _ = h.Write([]byte("main.Service." + method))
		return h.Sum32()
	}
	application.RegisterBindingMethodID((*Service).Version, id("Version"))
	application.RegisterBindingMethodID((*Service).State, id("State"))
	application.RegisterBindingMethodID((*Service).Add, id("Add"))
	application.RegisterBindingMethodID((*Service).AddMany, id("AddMany"))
	application.RegisterBindingMethodID((*Service).CheckNew, id("CheckNew"))
	application.RegisterBindingMethodID((*Service).CheckAll, id("CheckAll"))
	application.RegisterBindingMethodID((*Service).TestSignIn, id("TestSignIn"))
	application.RegisterBindingMethodID((*Service).Storage, id("Storage"))
	application.RegisterBindingMethodID((*Service).DeleteClassFiles, id("DeleteClassFiles"))
	application.RegisterBindingMethodID((*Service).Configure, id("Configure"))
	application.RegisterBindingMethodID((*Service).Start, id("Start"))
	application.RegisterBindingMethodID((*Service).StartNow, id("StartNow"))
	application.RegisterBindingMethodID((*Service).Pause, id("Pause"))
	application.RegisterBindingMethodID((*Service).PauseAll, id("PauseAll"))
	application.RegisterBindingMethodID((*Service).ResumeAll, id("ResumeAll"))
	application.RegisterBindingMethodID((*Service).Cancel, id("Cancel"))
	application.RegisterBindingMethodID((*Service).Remove, id("Remove"))
	application.RegisterBindingMethodID((*Service).ClearHistory, id("ClearHistory"))
	application.RegisterBindingMethodID((*Service).SetCollapsed, id("SetCollapsed"))
	application.RegisterBindingMethodID((*Service).OpenFolder, id("OpenFolder"))
	application.RegisterBindingMethodID((*Service).PickCookiesFile, id("PickCookiesFile"))
	application.RegisterBindingMethodID((*Service).PickOutputDir, id("PickOutputDir"))
	application.RegisterBindingMethodID((*Service).PickFFmpeg, id("PickFFmpeg"))
	application.RegisterBindingMethodID((*Service).SaveSettings, id("SaveSettings"))
	application.RegisterBindingMethodID((*Service).OpenExternal, id("OpenExternal"))
	application.RegisterBindingMethodID((*Service).OpenLogFolder, id("OpenLogFolder"))
	application.RegisterBindingMethodID((*Service).Quit, id("Quit"))
	application.RegisterBindingMethodID((*Service).WindowFailed, id("WindowFailed"))
}

// object runs a script in the page and returns what it reported: the object
// it returned, as JSON turned into Go.
func (u *ui) object(t *testing.T, script string) map[string]any {
	t.Helper()
	u.svc.window.ExecJS(`(async () => {
		let out;
		try {
			out = {ok: true, value: await (async () => {` + helpers + script + `})()};
		} catch (e) {
			out = {ok: false, error: String((e && e.stack) || e)};
		}
		return fetch("/__report", {method: "POST", body: JSON.stringify(out)});
	})()`)
	select {
	case raw := <-u.reports:
		var report struct {
			OK    bool            `json:"ok"`
			Value json.RawMessage `json:"value"`
			Error string          `json:"error"`
		}
		if err := json.Unmarshal([]byte(raw), &report); err != nil {
			t.Fatalf("the page reported %s, which is no JSON: %v", raw, err)
		}
		if !report.OK {
			t.Fatalf("the page's script failed:\n%s\n\nscript:\n%s", report.Error, script)
		}
		var value map[string]any
		if len(report.Value) > 0 && string(report.Value) != "null" {
			if err := json.Unmarshal(report.Value, &value); err != nil {
				t.Fatalf("the page returned %s, which is no object: %v", report.Value, err)
			}
		}
		return value
	case <-time.After(20 * time.Second):
		t.Fatalf("the page didn't answer in time; script:\n%s", script)
	}
	return nil
}

// want fails the test for every key in wants whose value differs. A list is
// compared item by item.
func (u *ui) want(t *testing.T, got map[string]any, wants ...any) {
	t.Helper()
	for i := 0; i+1 < len(wants); i += 2 {
		key, want := wants[i].(string), wants[i+1]
		if got == nil {
			t.Errorf("%s: nothing came back, want %v", key, want)
			continue
		}
		have := got[key]
		if w, ok := want.([]any); ok {
			have, want = joined(have), joined(w)
		}
		if fmt.Sprint(have) != fmt.Sprint(want) {
			t.Errorf("%s = %q, want %q", key, fmt.Sprint(have), fmt.Sprint(want))
		}
	}
}

// joined is a list the page returned as one line.
func joined(list any) string {
	items, _ := list.([]any)
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = fmt.Sprint(item)
	}
	return strings.Join(parts, "|")
}

// part is the object the page returned under that key.
func (u *ui) part(t *testing.T, got map[string]any, key string) map[string]any {
	t.Helper()
	part, ok := got[key].(map[string]any)
	if !ok {
		t.Fatalf("the page returned nothing named %q in %v", key, got)
	}
	return part
}

// show sends the page a state the way the app does, and waits until it drew
// it: until is a script that returns true then.
func (u *ui) show(t *testing.T, st State, until string) {
	t.Helper()
	u.emit(eventState, st)
	u.wait(t, until)
}

// wait polls the page until the script returns true, and fails the test if
// the page fails first.
func (u *ui) wait(t *testing.T, until string) {
	t.Helper()
	u.waitUpTo(t, 10*time.Second, until)
}

func (u *ui) waitUpTo(t *testing.T, howLong time.Duration, until string) {
	t.Helper()
	deadline := time.Now().Add(howLong)
	for time.Now().Before(deadline) {
		got := u.object(t, "return {until: !!("+until+"), errors: window.__errors}")
		u.noWindowFailure(t)
		if got["until"] == true {
			return
		}
		if errs, _ := got["errors"].([]any); len(errs) > 0 {
			t.Fatalf("the page failed: %v", errs)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the page never came to show:\n%s\nWhat it shows: %v", until, u.object(t, `return {
		cards: qa("#jobs .card").map((c) => text(c).slice(0, 60)), errors: window.__errors}`))
}

// noWindowFailure fails the test for anything the page said it failed at.
// An error in an event handler is dropped by the runtime without a word, so
// the page reports it to the app instead.
func (u *ui) noWindowFailure(t *testing.T) {
	t.Helper()
	if failed := u.svc.whatTheWindowFailedAt(); len(failed) > 0 {
		t.Fatalf("the window failed:\n%s", strings.Join(failed, "\n"))
	}
}

func (u *ui) emit(name string, data any) {
	u.app.Event.Emit(name, data)
}

// scroll brings a class card into view.
func (u *ui) scroll(t *testing.T, n int) {
	t.Helper()
	u.object(t, fmt.Sprintf(`card(%d).scrollIntoView({block: "start"}); return {}`, n))
}

// shoot saves a picture of the window where SKILLSHARE_UI_SHOTS says, after
// giving the page a moment to draw.
func (u *ui) shoot(t *testing.T, name string) {
	t.Helper()
	dir := os.Getenv("SKILLSHARE_UI_SHOTS")
	if dir == "" {
		return
	}
	time.Sleep(350 * time.Millisecond)
	if err := shoot(filepath.Join(dir, name+".png"), testTitle); err != nil {
		t.Errorf("picture %s: %v", name, err)
	}
}

func progressOf(id string, done, total int64, speed float64, eta int64) queue.JobProgress {
	return queue.JobProgress{ID: id, BytesDone: done, BytesTotal: total, Speed: speed, ETA: eta,
		Lessons: []queue.LessonProgress{
			{Number: 3, BytesDone: 3_000_000, BytesTotal: 8_000_000, Phase: "video"},
			{Number: 4, BytesDone: 2_000_000, BytesTotal: 2_000_000, Phase: "merging"},
		}}
}

// showcase is a state with a class in every state the page draws differently.
func showcase(st settings.Settings) State {
	video := func(n int, title, state string) queue.LessonView {
		return queue.LessonView{Number: n, Title: title, Duration: "10:00", HasVideo: true,
			File: fmt.Sprintf("%02d. %s.mp4", n, title), State: state, BytesTotal: -1}
	}
	job := func(id string, state queue.JobState, title string, lessons ...queue.LessonView) queue.JobView {
		for i := range lessons {
			lessons[i].Selected = true
		}
		return queue.JobView{ID: id, URL: "https://www.skillshare.com/en/classes/" + id, State: state,
			ClassID: 42, Title: title, Teacher: "Ada Lovelace", NumVideos: len(lessons), Duration: "1h 2m",
			Dir: st.OutputDir, Lessons: lessons,
			Qualities: []queue.QualityView{
				{Name: "1080p", Resolution: "1920x1080", Bandwidth: 5_000_000},
				{Name: "720p", Resolution: "1280x720", Bandwidth: 2_500_000},
				{Name: "360p", Resolution: "640x360", Bandwidth: 800_000}}}
	}

	ready := job("1", queue.JobReady, "Watercolor Basics",
		video(1, "Welcome & tools", "pending"), video(2, "Washes", "exists"), video(3, "Wet on wet", "pending"),
		queue.LessonView{Number: 4, Title: "Gallery tour", Duration: "4:12", State: "novideo", BytesTotal: -1},
		video(5, "First painting", "pending"))
	ready.Selection = queue.Selection{Quality: "720p", Lessons: []int{1, 3, 5}}
	ready.Lessons[1].Selected, ready.Lessons[3].Selected = false, false
	ready.LessonsDone, ready.LessonsRemaining = 1, 3

	running := job("2", queue.JobRunning, "Drawing From Scratch",
		video(1, "Materials", "done"), video(2, "Lines", "done"), video(3, "Shapes", "downloading"),
		video(4, "Light", "downloading"), video(5, "Shadow", "pending"), video(6, "A finished drawing", "pending"))
	running.Lessons[0].Resolution, running.Lessons[1].Resolution = "1280x720", "1280x720"
	running.Lessons[2].BytesDone, running.Lessons[2].BytesTotal, running.Lessons[2].Phase = 3_000_000, 8_000_000, "video"
	running.Lessons[3].BytesDone, running.Lessons[3].BytesTotal, running.Lessons[3].Phase = 2_000_000, 2_000_000, "merging"
	running.LessonsDone, running.LessonsRemaining = 2, 4
	running.Resources = []queue.ResourceView{{Name: "Project Guide", Size: "48.2 KB", State: "done"}}

	done := job("3", queue.JobDone, "Procreate for Beginners",
		video(1, "Getting started", "done"), video(2, "Brushes", "done"),
		video(3, "Layers", "done"), video(4, "Exporting", "failed"))
	done.Lessons[3].Error = "segment 3: 503 Service Unavailable"
	done.LessonsDone, done.LessonsFailed = 3, 1
	done.Resources = []queue.ResourceView{{Name: "brushes.zip", Size: "2.3 MB", State: "failed", Error: "404 Not Found"}}
	done.ResourcesFailed = 1

	stopped := job("4", queue.JobCancelled, "Character Design",
		video(1, "Silhouettes", "done"), video(2, "Faces", "pending"), video(3, "Hands", "pending"))
	stopped.Lessons[0].Resolution = "1280x720"
	stopped.LessonsDone, stopped.LessonsRemaining = 1, 2

	queued := job("5", queue.JobQueued, "Hand Lettering", video(1, "Strokes", "pending"), video(2, "Alphabet", "pending"))
	queued.LessonsRemaining = 2
	loading := job("6", queue.JobLoading, "")
	failed := job("7", queue.JobFailed, "")
	failed.URL, failed.Error = "https://www.skillshare.com/en/classes/7", "class not found (ID: 1234567)"

	return State{
		Version:  "v0.1.0",
		Settings: st,
		Jobs:     []queue.JobView{ready, running, done, stopped, queued, loading, failed},
		Busy:     true,
		Ffmpeg:   `C:\tools\ffmpeg.exe`,
		Update:   &desktop.Release{Version: "v0.2.0", URL: "https://github.com/hossanatito/skillshare-offline/releases/tag/v0.2.0"},
	}
}
