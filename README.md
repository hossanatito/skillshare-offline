# Skillshare Offline Downloader

A modern, robust downloader for Skillshare courses that supports the new Cloudflare Streams video platform (2025).

![Skillshare Offline 0.5.0 on Windows: a finished class and one downloading at 844 KB/s](docs/screenshots/app-v0.5.0.webp)

> [!NOTE]  
> This tool is for educational and archival purposes only. Please support the creators by purchasing a subscription.

> [!IMPORTANT]  
> This is a fork. Changes are pushed to **this repository only** (`hossanatito/skillshare-offline`). Never push to the original repository (`xenking/skillshare-offline`) or open a pull request against it. See [Contributing](#contributing).

## Features

- **Cloudflare Streams Support**: Handles the new video delivery system that broke legacy downloaders.
- **Parallel Downloads**: Downloads several videos and their pieces at once (adjustable; 2 videos × 4 pieces by default).
- **Quality Selection**: Cap the quality (e.g. `720p`) or default to the best available; list what a class offers with `--list-qualities`.
- **Project Resources**: Downloads included class resources (zip, pdf, etc.) and instructions.
- **Anti-Detection**: Built-in browser fingerprinting to bypass bot detection.
- **Clean Organization**: Videos named and numbered correctly (e.g., `01. Introduction.mp4`).
- **Resumable**: Skips files that are already downloaded, retries unfinished ones, and renames videos whose lesson number changed instead of downloading them again.
- **Windows desktop app**: `skillshare-dl-gui` puts a window in front of the same downloads: paste a class address, tick the lessons, watch the progress. See [Windows desktop app](#windows-desktop-app).

## Installation

### Instant Install (Go)

If you have Go installed, you can install the tool directly:

```bash
go install github.com/hossanatito/skillshare-offline@latest
```

This installs the binary as `skillshare-offline` (in `$(go env GOPATH)/bin`). The examples below call it `skillshare-dl`; substitute whichever name you have.

### Pre-built Binaries

Check the [Releases](https://github.com/hossanatito/skillshare-offline/releases) page for your operating system.

### Build from Source

**Requirements**:

- [Go](https://go.dev/dl/) 1.26+
- [ffmpeg](https://ffmpeg.org/download.html) (must be in your PATH)

```bash
git clone https://github.com/hossanatito/skillshare-offline.git
cd skillshare-offline
go build -o skillshare-dl .
```

Or with `make`:

| Command          | What it does                                                                        |
| ---------------- | ----------------------------------------------------------------------------------- |
| `make build`     | Builds `./skillshare-dl` for this machine                                           |
| `make check`     | Checks formatting, runs `go vet` and the tests (the video tests also need ffmpeg)   |
| `make build-all` | Builds release binaries into `dist/`, e.g. `dist/skillshare-dl-windows-amd64.exe` |
| `make gui-build` | Builds the Windows desktop app into `dist/` (Windows only; see below)             |

### GitHub Actions

- **CI** (`.github/workflows/ci.yml`) checks formatting and runs `go vet`, the tests and a build of every platform on each push and pull request. A second job does the same for the Windows desktop app on a Windows machine.
- **Release** (`.github/workflows/release.yml`) runs the same checks, then builds binaries for Windows, Linux and macOS and publishes them whenever a tag like `v1.0.0` is pushed. Each binary reports that tag with `skillshare-dl version`. The Windows desktop app is published alongside them, as `skillshare-dl-gui-windows-amd64.zip`.

## Activation

The app needs a license key before it downloads anything. Each key has a
validity (a day, a week, a month, a year, lifetime or a set number of days),
a download limit (so many classes a day, week, month or year, or unlimited)
and a number of computers it can be active on. The license server counts the
downloads, and a class counts once per period however often it is resumed.

```bash
skillshare-dl activate SSO-XXXXX-XXXXX-XXXXX-XXXXX-XXXXX   # this computer
skillshare-dl license      # the plan, its expiry and the downloads left
skillshare-dl deactivate   # frees this computer, to use the key on another
```

The desktop app asks for the key when it starts, and shows the license under
*Settings → License*.

Keys are made and managed in the admin dashboard of the license server, a
Cloudflare Worker in [`license-server/`](license-server/README.md). That page
also says how to deploy it and how to build the app against it.

## Usage

1. **Login to Skillshare** in your browser.
2. **Export your cookies** to a `cookies.txt` file (using a browser extension like "Get cookies.txt LOCALLY").
3. **Run the `download` command** (alias `dl`). The subcommand is required — flags go after it:

```bash
# Basic usage
./skillshare-dl download --url "class-url" --cookie-file cookies.txt

# Example
./skillshare-dl download \
  --url "https://www.skillshare.com/en/classes/3d-modeling-for-beginners/123456" \
  --cookie-file cookies.txt \
  --output-dir ./downloads

# Short flags, up to 720p, videos only
./skillshare-dl dl -c "class-url" -o ./downloads -q 720p --skip-resources

# See which qualities a class offers, without downloading
./skillshare-dl download --url "class-url" --list-qualities
```

Run `./skillshare-dl help` to list commands.

### Options

| Flag               | Short | Description                                                 | Default         |
| ------------------ | ----- | ----------------------------------------------------------- | --------------- |
| `--url`            | `-c`  | Full URL of the Skillshare class                            | (Required)      |
| `--cookie-file`    |       | Path to cookies file (Netscape `cookies.txt` or raw header) | `cookies.txt`   |
| `--output-dir`     | `-o`  | Directory to save downloads                                 | `./downloaded`  |
| `--quality`        | `-q`  | Highest quality to download: `720p`, `1080` or `1920x1080`  | Best available  |
| `--list-qualities` |       | List the qualities the class offers, then exit              | `false`         |
| `--skip-videos`    |       | Skip video downloads (resources only)                       | `false`         |
| `--skip-resources` |       | Skip class resources/attachments                            | `false`         |
| `--limit-rate`     |       | Most download speed, all downloads together: `2M`, `500K`   | No limit        |
| `--skip-subtitles` |       | Skip the subtitles saved next to each video                 | `false`         |
| `--parallel-videos`   |  | Videos downloaded at once (1–8)                          | `2`             |
| `--parallel-segments` |  | Pieces of each video downloaded at once (1–16)           | `4`             |
| `--verbose`        | `-v`  | Enable debug logging                                        | `false`         |

`--quality` is a ceiling: you get that quality if the class has it, otherwise the next lower one. If every stream is higher, the smallest one is used.

Lessons are numbered in class order (by the lesson rank Skillshare provides). Titles are turned into file names that work on Windows, macOS and Linux.

### Output layout

```
downloads/
└── [123456] Class Title/
    ├── 01. Introduction.mp4
    ├── 01. Introduction.vtt   subtitles, when the class has them
    ├── 02. ....mp4
    ├── playlist.m3u8          the videos in order, for any media player
    ├── class.json             title, teacher and lessons, for the app's library
    ├── cover.jpg              the class picture
    └── resources/
        ├── Project_Instructions.html
        └── attachment.zip
```

A class with subtitles in several languages gets one file per language, such as `01. Introduction.en.vtt`.

## Windows desktop app

`skillshare-dl-gui.exe` is the same downloader behind a window, for anyone who would rather not use a terminal. It does what the command-line tool does, one class at a time, and nothing more is installed: unzip it wherever you like and double-click it.

1. **Choose your `cookies.txt`.** Export it from the browser you are signed in to Skillshare with (as in [Usage](#usage)), then pick it in the app. The app remembers where it is and reads it again every time it downloads, so a freshly exported file is used without restarting.
2. **Paste the address of a class** and press **Add class**.
3. **Tick the lessons** you want. Lessons already in the folder are left out. Pick a quality if you like, then press **Download**.

Classes go to `Videos\Skillshare` in your home folder unless you choose another one in the settings. Each class gets its own folder, laid out as above.

**ffmpeg** is needed to save videos, and it isn't part of the zip. Download it from [ffmpeg.org](https://ffmpeg.org/download.html), unpack it, and either put `ffmpeg.exe` next to `skillshare-dl-gui.exe` or choose it in the settings. Until then the app says so at the top of its window and saves only the resources of a class.

**Closing the window** while classes are downloading hides it; the app carries on in the notification area next to the clock, where a click opens the window again and its menu pauses, resumes or stops everything, or quits. Starting the app a second time opens the window of the one that is running. With nothing downloading, closing the window quits. Both can be changed in the settings.

**Pause** a class to carry on later from where it stopped, even halfway through a lesson and after quitting the app; **Pause all** and **Resume all** are at the top of the list and in the tray menu. In the settings you can cap the **download speed** for all downloads together, and set **download hours** (say 01:00 to 07:00): a class started at another time waits for them, unless you press **Start now anyway**, and one still going when they end is paused until they start again.

With the window closed, the app's **tray icon** says what is going on, when you hover over it and on the first line of its menu ("Downloading 2 classes, 1.2 MB/s"). The menu opens the window, the library or the download folder, adds the class or teacher's profile whose address you copied, and pauses, resumes or stops everything; what can't be done right now is greyed out, and **Start waiting downloads now** starts classes waiting for the download hours.

**Paste several addresses at once**, one per line or however they come, and each becomes a class; a line under the box says which weren't added and why. **Paste a teacher's profile** (`skillshare.com/en/user/<name>`) to see all the classes on it, tick the ones you want and add them in one go; those already in your list are marked. Skillshare's website is behind a bot check that can turn the app away from a profile (the downloads use Skillshare's API, which isn't); the app then shows how to hand it the page from your browser instead: save the profile with Ctrl+S and open the saved page in the app, or copy the page's source (Ctrl+U, Ctrl+A, Ctrl+C) and paste it into the window. **Check for new lessons**, at the top of the list or on a class, reads finished classes again and ticks only the lessons added since you saved them. In the settings, **Test sign-in** asks Skillshare whether your `cookies.txt` still works, a guide there shows how to export it from Chrome, Edge or Firefox, and the app warns a few days before the sign-in in the file runs out.

A long list has a **search box, filters and a sort** above it, and each class shows its picture. The **Storage** page shows how much room each saved class takes and what is left on the drive, and can delete a class's files.

| | |
| --- | --- |
| ![Picking from a teacher's classes](docs/screenshots/phase4-teacher.png) | ![The library](docs/screenshots/phase2-library.png) |
| Picking from a teacher's classes | The library of saved classes |
| ![The player](docs/screenshots/phase2-player.png) | ![Paused and waiting classes](docs/screenshots/phase3-classes-light.png) |
| Watching a class offline | Paused, and waiting for the download hours |
| ![Search, filters and sort](docs/screenshots/phase5-classes.png) | ![The storage page](docs/screenshots/phase5-storage-light.png) |
| Search, filters and sort | How much room each class takes |

More pictures, in light and dark, are in [docs/screenshots](docs/screenshots/).

Other things worth knowing:

- Windows may show **SmartScreen** the first time, because the program isn't signed: choose **More info → Run anyway**.
- The app tells you when a **newer version** is out and opens its release page. It only asks GitHub, once per start.
- Settings are in `%APPDATA%\skillshare-offline\settings.json` and the log in `%LOCALAPPDATA%\skillshare-offline\logs\gui.log`. If the app ever closes on its own, the reason is in `crash.log` in the same folder (moved to `crash.previous.log` at the next start, and the Activity log says so); please attach it to a bug report. The settings window has a button that opens the log folder.
- **The list of classes is kept** in `%APPDATA%\skillshare-offline\history.json`, so it is back at the next start, each class folded as you left it: a class' title folds its lessons away. **Clear history** at the top of the window takes every class off the list; the folders stay as they are.
- To build it yourself you need Windows, Go, Node and the Wails CLI: `go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`, then `make gui-build`. `make gui-dev` runs it with the page reloading as you edit it. The code is in [gui/](gui/README.md).

## Troubleshooting

- **403 Forbidden / Authentication Failed**: Your `cookies.txt` might be expired or invalid. Refresh the skillshare page and export fresh cookies. The tool warns when the dates in the file say the sign-in has run out or soon will.
- **`unknown command` / `no such command "--url"`**: You left out the `download` subcommand. Use `skillshare-dl download --url ...`.
- **ffmpeg not found**: Ensure `ffmpeg` is installed and available in your system terminal.
- **TLS Handshake Error**: If you see networking errors, ensure you are not blocking Cloudflare domains. The tool uses a Firefox fingerprint to blend in.

## Contributing

All work on this project happens in **this repository**, [`hossanatito/skillshare-offline`](https://github.com/hossanatito/skillshare-offline). It is a fork of [`xenking/skillshare-offline`](https://github.com/xenking/skillshare-offline), and the original repository is to be left untouched. This applies to people and automated tools alike.

- **Push only to this fork.** The only remote is `origin` (`https://github.com/hossanatito/skillshare-offline.git`). Do not add the original repository as a remote, and do not push branches or commits to it.
- **Open pull requests only inside this fork.** The base repository must be `hossanatito/skillshare-offline`. GitHub defaults it to the original repository, so check the "base repository" dropdown before creating a pull request. Never open a pull request against `xenking/skillshare-offline`.

## License

MIT License. See [LICENSE](LICENSE) for details.

## Disclaimer

This software is provided "as is" without warranty of any kind. The authors are not responsible for any misuse.
