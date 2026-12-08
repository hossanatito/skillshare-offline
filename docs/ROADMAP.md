# Skillshare Offline: feature roadmap

The plan for the Windows desktop app (`gui/`) and the download code it shares with the command-line tool (`internal/`). Features are grouped into phases. Features in the same phase touch the same parts of the code, so they are built and tested together.

## How to use this plan

- Tick a feature's box (`- [x]`) in the same change that ships it. Tick the phase's own box once every feature in it is done.
- Each feature lists where the work goes and what "done" means. Change the plan when the code teaches us something; don't leave it out of date.
- Every phase ends with the same checks: `go test ./...`, the desktop UI test on Windows (`SKILLSHARE_UI_TEST=1 go test ./gui/`), and new screenshots in `docs/screenshots/`.
- Where the plan says **Research first**, the Skillshare site has to be checked before any code is written: nothing in the current code shows how that data is served.

## Overview

| Phase | Theme | Features | Status |
| ----- | ----- | -------- | ------ |
| 1 | Quick wins | Notifications, retry failed lessons, theme setting, keyboard shortcuts, start with Windows | Built; to be checked on Windows |
| 2 | Watch offline | Library and player, subtitles, playlist export | Built; to be checked on Windows |
| 3 | Control downloads | Pause and resume, speed limit, scheduled downloads | Built; to be checked on Windows |
| 4 | Get classes in faster | Add many at once, whole teacher or saved list, check for new lessons, easier sign-in | Built, the saved list left out; to be checked on Windows |
| 5 | Organise the list | Search, filter and sort, class thumbnails, storage view | Built; to be checked on Windows |

The order is by value and by what builds on what. Phase 1 is small and makes daily use nicer. Phase 2 is the biggest change: the app becomes a place to watch classes, not just save them. Phases 3 to 5 make the list easier to manage once it grows.

---

## - [ ] Phase 1: Quick wins

Small features, mostly in `gui/`, that need no change to how downloads work.

- [ ] **Checked on Windows.** Every feature below is built, its Go tests pass and the page was tried in Chromium. Still to do on a Windows machine: see a notification and click it, turn "Start with Windows" on and off and sign in again, and run the UI test (`SKILLSHARE_UI_TEST=1 go test ./gui/`). Tick this, and the phase, once that's done.

### - [x] 1.1 Notifications

A Windows notification when a class finishes, fails or is stopped. Clicking it opens the window on that class.

- **Where:** `gui/events.go` already sees every change of state. Send a notification on the move from `running` to `done` / `failed` / `cancelled`, through Wails' notification service.
- **Setting:** "Notify me when a class finishes" (on by default), on the Settings page under Window.
- **Done when:** a finished class notifies once (not once per lesson), and no notification shows while the window has focus.
- **Built:** `queue.Hooks.Finished` tells the app once per run; `gui/notify.go` words the notification and skips it when the window has focus or the app is quitting. If Windows won't register the app for notifications, the app starts without them and logs why.

### - [x] 1.2 Retry only the failed lessons

A "Retry failed" button on a class that ended with failed lessons. It ticks exactly those lessons and starts them.

- **Where:** `gui/frontend/src/main.js` (button and ticks), reusing `Service.Configure` and `Service.Start`. No Go change expected.
- **Done when:** a class with 1 failed lesson out of 4 shows "Retry 1 failed lesson" and downloads only that one.
- **Built:** when only failed lessons are left, the main button becomes "Retry N failed lessons"; when other lessons are left too, a second button retries just the failed ones.

### - [x] 1.3 Theme setting

Light, dark, or follow Windows (the default), on the Settings page.

- **Where:** a `theme` field in `internal/settings`. The page sets `data-theme` on `<html>`, and `style.css` moves its light colours from the `prefers-color-scheme` media query into `[data-theme="light"]`, with the media query kept for "system".
- **Done when:** the choice applies at once, without a flash of the wrong theme on start, and is kept between starts.
- **Built:** the look is written on `<html data-theme>` by a small script in `index.html` before anything is drawn, and kept up to date by `main.js`, which also follows Windows when it switches while the app is open.

### - [x] 1.4 Keyboard shortcuts

| Keys | Does |
| ---- | ---- |
| `Ctrl+V` (focus not in a field) | Puts the clipboard in the address box and adds the class |
| `Ctrl+L` | Puts the cursor in the address box |
| `Ctrl+,` | Opens Settings |
| `Ctrl+1` | Goes back to Classes |
| `Esc` | Leaves Settings, or closes the log |

- **Where:** `gui/frontend/src/main.js`. Each shortcut appears in its button's tooltip.
- **Done when:** none of them fire while typing in a field, except `Esc`.
- **Built:** `Ctrl+V` works through the page's paste event, so it needs no clipboard permission.

### - [x] 1.5 Start with Windows

"Start Skillshare Offline when I sign in to Windows", with the window hidden in the tray.

- **Where:** a `startWithWindows` setting. Turning it on writes the app's path, with a `--minimized` flag, to `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`; turning it off removes the entry. `gui/main.go` starts hidden when given `--minimized`.
- **Done when:** the registry entry follows the setting, and moving the app's exe updates the entry at the next start.
- **Built:** `gui/autostart.go`. The entry is written when the setting changes and again at every start while it is on.

---

## - [ ] Phase 2: Watch offline

The app becomes a place to watch saved classes. These three features share the work of reading a class folder back from disk.

- [ ] **Checked on Windows.** Every feature below is built, its Go tests pass and the page was tried in Chromium with sample videos. Still to do on a Windows machine: play a real class in the app (seeking included, which depends on WebView2 passing range requests to the handler), check that progress survives a restart, download a class that has captions on Skillshare and see its `.vtt` in the player, open `playlist.m3u8` in VLC, and run the UI test. Tick this, and the phase, once that's done.

### - [x] 2.1 Library and player

A **Library** page in the sidebar showing every class saved in the output folder, including ones downloaded with the command-line tool. Opening a class shows its lessons and plays them in the app.

- **Library:** scan `OutputDir` for class folders and their `NN. Title.mp4` files (the naming in `internal/app` is already reliable). A small `class.json` written next to the videos at download time keeps the title, teacher and lesson order, so the Library doesn't have to guess from file names. Older folders without it fall back to file names.
- **Player:** an HTML `<video>` element. The videos are served to the page by a new handler in `gui/main.go` that only serves files inside `OutputDir`, by class and lesson, never by a raw path from the page (the page knows no paths today, and that rule stays).
- **Progress:** where each lesson was left and which are watched, kept in `watch.json` next to `history.json`. "Continue" opens the last lesson at the last second.
- **Player controls:** play/pause, seek, speed (0.75× to 2×), full screen, next lesson, and keyboard (Space, ←/→, F).
- **Done when:** a class saved by the CLI shows up in the Library, plays, and remembers where it was left after a restart.
- **Built:** `internal/library` reads the class folders (`Scan`), serves their files under `/media/<folder>/<file>` (`Handler`, which accepts only a plain folder name inside the output folder and a plain `.mp4`, `.vtt` or picture name inside it, no links) and keeps `watch.json` (`Progress`). `internal/app` writes `class.json` and `cover.jpg` at the start of every run. The page: `gui/frontend/src/library.js`, a Library page (Ctrl+2) with "Continue watching" and search, and a player page with the lesson list, speed, subtitles, full screen, mark as watched, the next lesson playing on its own, and keys (Space/K, ←/→, J/L, F, M, N, P, C, [ and ]). A lesson counts as watched within 15 seconds of its end (or a twentieth of a short one). Finished classes in the list get a **Watch** button.

### - [x] 2.2 Subtitles

Save each lesson's captions as `NN. Title.vtt` next to its video, and show them in the player with an on/off button.

- **Research first:** the class data the code reads (`internal/skillshare/models.go`) has no captions. Find where Skillshare's player loads them (the Cloudflare Stream manifest may list subtitle tracks, or the site may have its own captions request).
- **Where:** `internal/cloudflare` or `internal/skillshare` for fetching, `internal/app` for saving next to the video, and a "Get subtitles" tick next to "Get the class resources" in each class card.
- **Done when:** a class with captions saves a `.vtt` per lesson, the player shows them, and a class without captions downloads as before.
- **Built:** `internal/cloudflare/subtitles.go` reads the `SUBTITLES` tracks of the stream's master playlist (Cloudflare Stream lists captions there), joins each track's WebVTT pieces into one file and saves it as `NN. Title.vtt`, or `NN. Title.<language>.vtt` when there are several. A failure is a warning and never fails the lesson. Instead of a tick per class it is a setting ("Save subtitles with the videos", on by default) and `--skip-subtitles` for the CLI. Lessons already saved get their subtitles on the next run.
- **Not confirmed on a real class:** this sandbox can't reach Skillshare, so the track format is the one Cloudflare documents. Cue times are kept as they are; if a real class shows captions out of step, its `X-TIMESTAMP-MAP` needs applying in `mergeWebVTT`.

### - [x] 2.3 Playlist export

Write `playlist.m3u8` in each class folder, listing its lessons in order with their titles, so the class opens as one playlist in VLC, Windows Media Player or Plex.

- **Where:** `internal/app`, at the end of a download, from the same data as `class.json`. The CLI gets it too.
- **Done when:** opening the file in VLC plays the lessons in order with their titles.
- **Built:** `writePlaylist` in `internal/app/info.go`, at the end of every run that downloads videos (CLI and app), listing only the videos that are there, with their lengths when Skillshare gives them.

---

## - [ ] Phase 3: Control downloads

Three features that all change how `internal/queue` and the downloader run, so they are built and tested together.

- [ ] **Checked on Windows.** Every feature below is built and its Go tests pass (the queue's with the race detector), and the page was tried in Chromium against a mock of the app. Still to do on a Windows machine: pause a class halfway through a long lesson, quit, start the app again and resume it, and see in the log that only the missing pieces are fetched; set a 1 MB/s limit with 2 videos at once and watch the speed shown; set the hours to start a few minutes from now and see a class wait, start, and pause when they end; try the tray menu: its first line and the icon's tooltip while classes download, wait and are paused, each entry greyed out when it can't do anything, "Add copied address" with a class and with a teacher's profile copied, and "Open library" and "Open download folder"; run the UI test. Tick this, and the phase, once that's done.

### - [x] 3.1 Pause and resume

Pause one class, or all of them, and pick up later where it stopped, without starting lessons again.

- **Where:** a `paused` state in `internal/queue`. Pausing cancels the class's context but keeps its finished pieces; resuming starts it again, and the resume logic that already exists skips what is done. Pause/Resume buttons on the card, and "Pause all" in the tray menu.
- **Done when:** pausing halfway through a lesson and resuming downloads only what was missing, and the paused state is kept across a restart.
- **Built:** a `paused` state in `internal/queue` with `Pause`, `PauseAll` and `ResumeAll`; `Start` resumes. A pause stops the run's context with `cloudflare.ErrPaused` as its cause. The downloader then keeps the lesson's `.segments_<file>` folder, which any other stop removes, and the next run skips each piece already in it, so a lesson carries on from its last finished piece, not just from its last finished lesson. A `stream.txt` in that folder names the quality the pieces are from; pieces of another quality are thrown away. Cancelling or removing a paused class throws its pieces away. Closing the app pauses what was on its way, and the next start shows it paused. The card gets Pause, Resume and Cancel; the list gets "Pause all" / "Resume all" at the top; the tray menu gets both.

### - [x] 3.2 Download speed limit

An optional cap on download speed (for example 2 MB/s), shared by every download at once.

- **Where:** one shared rate limiter (`golang.org/x/time/rate`) wrapped around the readers in `internal/cloudflare`, with a `speedLimit` setting (0 means no limit) under Speed in Settings, and a `--limit-rate` flag for the CLI.
- **Done when:** with a 1 MB/s cap, the total speed shown stays at about 1 MB/s whatever the number of parallel videos.
- **Built:** `internal/throttle`, a small token bucket of our own instead of `x/time/rate` (it needs no new module, its rate changes while downloads run, and its tests run on a fake clock). One limiter is shared by the video pieces and the class resources of every download. Settings has "Speed limit" in MB/s under Speed (empty is none, 50 KB/s at least); the CLI takes `--limit-rate 2M` (also `500K`, `1.5MB`, plain bytes). Subtitles, which are tiny, aren't limited. On resume, the pieces kept from before count as done at once, so the first speed reading after a resume can be high.

### - [x] 3.3 Scheduled downloads

"Only download between 01:00 and 07:00": classes started outside that window wait as queued and start on their own when it opens.

- **Where:** a schedule setting (on/off, start time, end time) and a check in the queue's pump. An override button on a waiting class: "Start now anyway".
- **Done when:** a class added at 22:00 waits, starts at 01:00, and pauses (using 3.1) at 07:00 if it isn't finished.
- **Built:** `queue.Window` (`internal/queue/schedule.go`) and `Queue.SetSchedule`. Hours that end before they start go over midnight (22:00 to 06:00). A class started outside them stays queued with a "Scheduled" pill and "Starts at 01:00"; the pump looks at the clock every 30 seconds, and a run still going when the hours end keeps its pieces and goes back to waiting, then carries on when they start again. "Start now anyway" runs a class outside the hours. Classes waiting for the hours still wait after a restart. Settings has a Schedule group: on/off, From and Until.

---

## - [ ] Phase 4: Get classes in faster

Features that add classes or refresh them from the site. They share the address handling in `queue.Add` and the class data request in `internal/skillshare`.

- [ ] **Checked on Windows.** Every feature below is built (4.2 without the saved list), their Go tests pass (the queue's with the race detector), and the page was tried in Chromium against a mock of the app. Still to do on a Windows machine: paste a list of 5 addresses, one wrong, into the box and with Ctrl+V outside it; paste a teacher's profile address, untick a class, add the rest, and open the profile again to see them marked as in the list; check a class you saved a while ago for new lessons; press Test sign-in with a good and with an old `cookies.txt`; run the UI test.

### - [x] 4.1 Add many classes at once

Paste several addresses at once (one per line, or separated by spaces) and each becomes a class in the list.

- **Where:** `main.js` splits the input, and the Go side adds each address and reports which failed and why. Duplicates of a class already in the list are skipped with a note.
- **Optional:** "Watch the clipboard": when a Skillshare class address is copied anywhere, the app offers to add it. Off by default.
- **Done when:** pasting 5 addresses, one of them wrong, adds 4 classes and names the one that failed.
- **Built:** `Queue.AddMany` and `queue.Addresses` (`internal/queue/many.go`) pick the addresses out of any text (lines, spaces, commas, or none at all, as when a one-line box dropped the line breaks), skip classes already in the list or twice in the text, and read three classes at a time. The page sends a pasted list straight to it, from the address box or Ctrl+V anywhere, and says in a line under the box what was added, skipped or refused, and why. "Watch the clipboard" is not built: it would need a timer reading the clipboard from Go, and pasting a list covers the need.

### - [x] 4.2 Whole teacher or saved list

**Saved list left out:** only the teacher half is built; the "Saved classes" page was dropped from this phase.

Paste a teacher's profile address or your "Saved classes" page, and pick which of its classes to add.

- **Research first:** find the requests the site makes for a teacher's classes and for the signed-in user's saved list. Neither is used anywhere in the code today.
- **Where:** new requests in `internal/skillshare`, and a picker in the page listing the classes found, with ticks.
- **Done when:** a teacher's address lists their classes, and the ticked ones are added like single classes.
- **Research (teacher):** a capture of a teacher's profile showed no separate request for the classes: the profile page carries them in a script, as `SS.serverBootstrap = {...}`, under `pageData.sections`; the sections of type `classes` hold, for each class, its title, address (`/en/classes/<slug>/<id>`), length, number of students and picture. Three profiles were captured: 26 classes in 5 sections, 22 in 5, and 1 in 1. The other class links in those pages were in projects and discussions, so other people's classes; the sections are what the profile offers.
- **Built (teacher):** `skillshare.ParseTeacherURL` knows `skillshare.com/en/user/<name>` (with or without the language), and `Client.FetchTeacher` reads the profile page and `ParseTeacherPage` lists its published classes once each, in the page's order, with the section they're under (`internal/skillshare/teacher.go`; the test page in `testdata` is made up, in the shape of the real one). A private profile, or a page without the data, is an error that says so. In the window, a teacher's address in the box opens a list of the classes with ticks, grouped by section, with length and students; the ones in the list already are marked and can't be ticked, and the rest start ticked. **Add N classes** hands the ticked addresses to `AddMany`, so they are added just like a pasted list. Esc or **Cancel** closes it. A teacher's address inside a pasted list is not added, with a line saying to add it on its own.

### - [x] 4.3 Check for new lessons

Classes sometimes gain lessons after they were saved. A "Check for new lessons" action, on each class and for the whole list, reads the class again and offers anything new.

- **Where:** `queue` re-reads a finished class (`ensureLoaded` already knows how) and compares lessons. Cards show "2 new lessons".
- **Done when:** a saved class with a lesson added on the site shows that lesson as new and downloads only it.
- **Built:** `Queue.CheckNew` and `CheckAll` (`internal/queue/check.go`) read finished, stopped or failed classes again, three at a time, into the folder they already have. A lesson is new when the class had none with its title; new lessons are marked "New since the class was saved", the card gets an "N new lessons" pill, and only they are ticked, so **Download** gets just them. With nothing new, what was ticked stays ticked. The marks are kept with the list until the lessons are saved. A class can't be started, changed or removed while it is read. Each card has **New lessons?**, and the top of the list **Check for new lessons**. A lesson inserted in the middle of a class shifts the numbers in the file names after it, so those later lessons are downloaded again under their new names; that is how files are named today, not something this check adds.

### - [x] 4.4 Easier sign-in

Make `cookies.txt` less of a hurdle.

- **Test sign-in:** a button that makes one request with the cookies and says whether Skillshare accepts them.
- **Expiry warning:** read the cookies' expiry dates and warn a few days before the sign-in runs out.
- **Help:** a short guide in the page with the steps for Chrome, Edge and Firefox.
- **Where:** `internal/skillshare/cookiesafety.go` already reads the file, and the result shows on the Settings page and in the banner.
- **Done when:** an expired file is named as expired before a download fails because of it.
- **Built:** `skillshare.ReadSignInExpiry` takes the latest expiry date of the file's Skillshare cookies that may sign in, leaving out analytics, consent and bot-check cookies and those without a date. Within 5 days of it, or after, a banner names the file and the date, with **How to export it** and **Choose cookies.txt**; Settings shows the date. The CLI prints the same as a warning. **Test sign-in** (`Client.CheckSignIn`) asks for the stream of the last lesson of a class in the list (the first ones are often free previews), and says whether Skillshare took the cookies, refused them, or couldn't be asked. A guide for Chrome, Edge and Firefox folds out under the cookies field.
- **Not confirmed on a real file:** this machine can't reach Skillshare, so which cookie holds the sign-in is a guess from the cookie names. The date is the latest of the possible ones, so it may say a sign-in lasts longer than it does, but never shorter; Test sign-in is the sure answer. The test needs a class in the list.

---

## - [ ] Phase 5: Organise the list

Make a long list easy to find things in. All three features work on the class cards and what they show.

- [ ] **Checked on Windows.** Every feature below is built, its Go tests pass, and the page was tried in Chromium against a mock of the app. Still to do on a Windows machine: add a class and see its picture in the list, then again after a restart with the network off; compare a few sizes on the Storage page with Explorer's (right-click the folder, Properties, "Size"); delete a class's files and see it leave the list and the Library; run the UI test.

### - [x] 5.1 Search, filter and sort

A search box (title or teacher), filter chips (All, Downloading, Finished, Failed) and sort (newest, title, teacher).

- **Where:** `main.js` only; the list is already in the page. The chosen filter and sort are kept between starts.
- **Done when:** with 50 classes, typing three letters narrows the list without lag.
- **Built:** a bar above the list once it has two classes: a search box (title, teacher or address; every word must match, case and accents ignored), chips with counts (All, Downloading, Finished, Failed or stopped; "Downloading" takes in queued, paused and classes being read too) and a sort (oldest first, newest first, title, teacher). The filter and the sort are kept in the page between starts; the search isn't. Cards that don't match are hidden, not redrawn, and only moved when the order changes, so typing stays quick. "No class matches" offers to show them all.

### - [x] 5.2 Class thumbnails

Show the class cover image instead of the letter square, in the list and in the Library.

- **Partly built in Phase 2:** each run saves `cover.jpg` and the Library shows it. What's left is the list of classes.
- **Where:** the class data already carries `image_thumbnail` and `image_huge` (`internal/skillshare/models.go`). Save the image as `cover.jpg` in the class folder when the class is added, and serve it like the videos (2.1), so it shows offline too. The letter square stays as the fallback.
- **Done when:** covers show offline after a restart, and a class without one shows its letter.
- **Built:** when a class is read, its small picture (`image_thumbnail`) is saved to `%APPDATA%\skillshare-offline\covers\<class id>.jpg`, not in the class folder: a class you only add and never download gets no folder. Once a download has saved `cover.jpg` in the class folder, that one is used. The pictures are served under `/covers/<class id>` (`library.CoverHandler`), only for classes in the list and only if the file really is a picture. Taking a class off the list deletes its kept picture. A picture that fails to load leaves the letter.

### - [x] 5.3 Storage view

How much disk each class uses, the total, and the free space left on the drive, with "Delete files" next to "Remove from list".

- **Where:** a Go method that sums each class folder's size. Deleting asks first, names the folder, and only removes files inside `OutputDir`.
- **Done when:** sizes match Explorer's, and deleting a class frees its space and removes it from the list and the Library.
- **Built:** a **Storage** page (Ctrl+3) with the space the classes use, their number, and the free space on the drive (`fsutil.FreeSpace`), then every class folder, largest first, with its picture, size, a bar and **Open** / **Delete files**. Sizes add up every file in the folder, resources and kept pieces included, without following links, as Explorer's "Size" does. Only folders that look like class folders (named `[id] Title`, or holding `class.json`) are listed or can be deleted, so other folders in the output folder are never touched. Deleting asks first, naming the folder and its size, and is refused while that class is downloading or being read. The class then leaves the list; the Library no longer finds it. "Delete files" lives on the Storage page rather than on each card, which already has many buttons.
