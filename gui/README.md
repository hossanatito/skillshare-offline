# Skillshare Offline, the Windows desktop app

`skillshare-dl-gui.exe` is [skillshare-dl](../README.md) behind a window: a place to paste a class address, tick its lessons and watch it download. It adds nothing to the download itself, which lives in `internal/` and is shared with the command-line tool.

## Keyboard shortcuts

| Keys | Does |
| ---- | ---- |
| `Ctrl+V` (not in a field) | Adds the class whose address was copied |
| `Ctrl+L` | Puts the cursor in the address box |
| `Ctrl+,` | Opens Settings |
| `Ctrl+1` | Goes back to the classes |
| `Ctrl+2` | Opens the Library |
| `Ctrl+3` | Opens Storage |
| `Esc` | Leaves the player or Settings, or closes the log |

In the player:

| Keys | Does |
| ---- | ---- |
| `Space` or `K` | Plays or pauses |
| `←` `→` | 5 seconds back or on |
| `J` `L` | 10 seconds back or on |
| `F` | Full screen |
| `M` | Mute |
| `N` `P` | Next or previous lesson |
| `C` | Subtitles on or off |
| `[` `]` | Slower or faster |

## Building

Needs Windows, Go, Node and the Wails CLI:

```bat
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
make gui-build
```

That puts `dist/skillshare-dl-gui-windows-amd64.exe` next to the command-line tool's binaries. `make gui-dev` runs the app while the page reloads as it is edited.

## How it is put together

| Where            | What it is                                                                                                      |
| ---------------- | --------------------------------------------------------------------------------------------------------------- |
| `main.go`        | The app: window, tray, single instance, what closing the window does                                            |
| `tray.go`        | The tray icon's menu and tooltip, which say what is going on and grey out what can't be done                    |
| `service.go`     | What the page can call. Every exported method becomes a function in `frontend/bindings`                          |
| `downloads.go`   | Connects the list of classes (`internal/queue`) to the downloads (`internal/app`), reading the cookies file each time |
| `events.go`      | Tells the page what changed, a few times a second at most, and asks GitHub about a newer version                 |
| `history.go`     | Keeps the list of classes between starts, in `history.json` next to the settings, and puts it back                 |
| `logging.go`     | The log file                                                                                                     |
| `notify.go`      | The Windows notification when a class has finished, and what clicking it does                                    |
| `autostart.go`   | Starting with Windows, through the user's `Run` key in the registry                                              |
| `library.go`     | The Library: the saved classes, watch progress, and opening a class folder (`internal/library` does the work) |
| `frontend/`      | The page: plain HTML, CSS and JavaScript, no framework                                                          |

Two rules hold it together:

- **The page knows no secrets.** It gets the path of the cookies file and never its contents, and whatever it sends is checked again in Go.
- **Only this folder imports Wails.** Every Go file here carries `//go:build windows`, so the other platforms never compile it and the tests of `internal/` run everywhere.

After changing what `Service` offers, run `wails3 generate bindings` (the build does it too): the page calls methods by a number derived from their names.

## Testing

`go test ./...` from the repository root compiles the app, once the page has been built at least once: the app embeds `frontend/dist`, which isn't in the repository (CI builds before it tests, for that reason). One test opens the real window and needs a desktop to show it on, so it only runs when asked:

```bat
set SKILLSHARE_UI_TEST=1
set SKILLSHARE_UI_SHOTS=shots
go test ./gui/
```

It starts the app on made-up settings, sends the page classes in every state there is, checks what the page makes of them (folding a class and clearing the list included), and leaves a picture of each step in `shots`. With `SKILLSHARE_UI_NETWORK=1` it also asks the real site for a class that doesn't exist, to see the answer arrive.
