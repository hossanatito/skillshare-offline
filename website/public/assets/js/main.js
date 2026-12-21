/* Skillshare Offline — Landing Page interactions
   - Hero Light / Dark preview switcher
   - Interactive Product Tour tabs
   - Accessible mobile navigation drawer
   - Live latest release lookup from GitHub API (falls back gracefully to v0.5.2) */

(() => {
  const REPO = "hossanatito/skillshare-offline";
  const FALLBACK_VERSION = "v0.5.2";
  const FALLBACK_ASSET = "skillshare-dl-gui-windows-amd64.zip";

  /* 1. Mobile navigation drawer */
  const menuBtn = document.querySelector("[data-menu-toggle]");
  const drawer = document.querySelector("[data-mobile-drawer]");
  if (menuBtn && drawer) {
    const closeDrawer = () => {
      drawer.hidden = true;
      menuBtn.setAttribute("aria-expanded", "false");
      document.body.style.overflow = "";
    };

    const openDrawer = () => {
      drawer.hidden = false;
      menuBtn.setAttribute("aria-expanded", "true");
      document.body.style.overflow = "hidden";
    };

    menuBtn.addEventListener("click", () => {
      if (drawer.hidden) {
        openDrawer();
      } else {
        closeDrawer();
      }
    });

    drawer.querySelectorAll("a").forEach((link) => {
      link.addEventListener("click", closeDrawer);
    });

    document.addEventListener("keydown", (event) => {
      if (event.key === "Escape" && !drawer.hidden) {
        closeDrawer();
        menuBtn.focus();
      }
    });
  }

  /* 2. Hero Light / Dark preview toggle */
  const heroImg = document.querySelector("[data-hero-img]");
  const themeButtons = document.querySelectorAll("[data-preview-theme]");
  if (heroImg && themeButtons.length) {
    const sources = {
      light: {
        src: "/assets/img/classes-light.webp",
        alt: "Skillshare Offline on Windows in light mode showing active class downloads, filters, and lesson progress"
      },
      dark: {
        src: "/assets/img/classes-dark.webp",
        alt: "Skillshare Offline on Windows in dark mode showing active class downloads, filters, and lesson progress"
      }
    };

    themeButtons.forEach((btn) => {
      btn.addEventListener("click", () => {
        const mode = btn.getAttribute("data-preview-theme");
        const next = sources[mode];
        if (!next) return;

        themeButtons.forEach((b) => {
          b.setAttribute("aria-pressed", String(b === btn));
        });
        heroImg.src = next.src;
        heroImg.alt = next.alt;
      });
    });
  }

  /* 3. Interactive Product Tour tabs */
  const tourTabs = document.querySelectorAll("[data-tour-tab]");
  const tourImg = document.querySelector("[data-tour-img]");
  const tourTag = document.querySelector("[data-tour-tag]");
  const tourTitle = document.querySelector("[data-tour-title]");
  const tourDesc = document.querySelector("[data-tour-desc]");
  const tourList = document.querySelector("[data-tour-list]");

  const TOUR_DATA = {
    queue: {
      src: "/assets/img/lessons-light.webp",
      alt: "Skillshare Offline lesson picker with resolution selector and resource checkbox",
      tag: "Download Queue",
      title: "Pick exact lessons and video quality",
      desc: "Paste one class URL or a whole list. Already-saved lessons are skipped automatically, and renamed lessons are matched without downloading twice.",
      bullets: [
        "Set a resolution ceiling such as 720p, 1080p, or best available",
        "Download class resources, PDFs, and project files alongside videos",
        "Check finished classes anytime to pull newly added lessons"
      ]
    },
    library: {
      src: "/assets/img/library-light.webp",
      alt: "Skillshare Offline Library showing Continue Watching and saved class cards",
      tag: "Offline Library",
      title: "Every saved class, organized for offline study",
      desc: "Browse your downloaded courses by cover art, search by title or teacher, and pick up right where you left off without an internet connection.",
      bullets: [
        "Continue Watching banner tracks your exact timestamp per lesson",
        "Tracks watched progress across every saved course",
        "Works completely offline on flights, commutes, or slow networks"
      ]
    },
    player: {
      src: "/assets/img/player-light.webp",
      alt: "Skillshare Offline built-in video player with playback speed, subtitles, and lesson sidebar",
      tag: "Built-in Player",
      title: "Watch with speed controls and subtitles",
      desc: "A focused video player built directly into the app—complete with multi-language WebVTT subtitles, lesson navigation, and keyboard shortcuts.",
      bullets: [
        "Playback speeds from 0.75x up to 2x with Space, J, L, C, F, and N shortcuts",
        "Automatic .vtt subtitle loading for every language included in the class",
        "One-click access to class resources and the local folder on disk"
      ]
    },
    teacher: {
      src: "/assets/img/teacher-light.webp",
      alt: "Skillshare Offline teacher profile picker listing courses to queue in bulk",
      tag: "Teacher Profiles",
      title: "Queue an entire teacher catalog in one step",
      desc: "Paste any Skillshare teacher profile URL to inspect every class they teach. Courses already in your list are marked so you never duplicate downloads.",
      bullets: [
        "Tick individual classes or select an entire catalog at once",
        "Built-in browser source fallback when Skillshare shows a bot check",
        "Preserves teacher metadata and cover images in your local library"
      ]
    },
    storage: {
      src: "/assets/img/storage-light.webp",
      alt: "Skillshare Offline Storage view showing gigabytes used per class and free disk space",
      tag: "Storage Manager",
      title: "See exactly what each course uses on disk",
      desc: "Keep your drive tidy with a per-class breakdown of disk usage, free space remaining, and one-click folder opening or cleanup.",
      bullets: [
        "Measures total space used across your Videos\\Skillshare folder",
        "Shows remaining free space on the destination drive",
        "Delete finished class files safely when you want room back"
      ]
    }
  };

  const CHECK_SVG = `<svg viewBox="0 0 20 20" fill="none" aria-hidden="true"><path d="M5 10.5l3.2 3.2L15 7" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg>`;

  if (tourTabs.length && tourImg && tourTitle && tourDesc && tourList) {
    tourTabs.forEach((tab) => {
      tab.addEventListener("click", () => {
        const key = tab.getAttribute("data-tour-tab");
        const item = TOUR_DATA[key];
        if (!item) return;

        tourTabs.forEach((t) => {
          const selected = t === tab;
          t.setAttribute("aria-selected", String(selected));
          t.setAttribute("tabindex", selected ? "0" : "-1");
        });

        tourImg.src = item.src;
        tourImg.alt = item.alt;
        if (tourTag) tourTag.textContent = item.tag;
        tourTitle.textContent = item.title;
        tourDesc.textContent = item.desc;
        tourList.innerHTML = item.bullets
          .map((text) => `<li>${CHECK_SVG}<span>${text}</span></li>`)
          .join("");
      });
    });
  }

  /* 4. Live GitHub latest release lookup (progressive enhancement) */
  const formatBytes = (bytes) => {
    if (!Number.isFinite(bytes) || bytes <= 0) return "7.7 MB";
    const mb = bytes / (1024 * 1024);
    return `${mb.toFixed(1)} MB`;
  };

  fetch(`https://api.github.com/repos/${REPO}/releases/latest`, {
    headers: { Accept: "application/vnd.github+json" }
  })
    .then((res) => (res.ok ? res.json() : null))
    .then((release) => {
      if (!release || !release.tag_name) return;
      const version = release.tag_name;
      const guiAsset = Array.isArray(release.assets)
        ? release.assets.find((a) => a.name && a.name.includes("gui-windows"))
        : null;

      document.querySelectorAll("[data-release-version]").forEach((el) => {
        el.textContent = version;
      });

      if (guiAsset && guiAsset.browser_download_url) {
        document.querySelectorAll("[data-download-zip]").forEach((link) => {
          link.href = guiAsset.browser_download_url;
        });
        document.querySelectorAll("[data-release-size]").forEach((el) => {
          el.textContent = formatBytes(guiAsset.size);
        });
      }
    })
    .catch(() => {
      /* Keep static v0.5.2 fallback silently */
      void FALLBACK_VERSION;
      void FALLBACK_ASSET;
    });
})();
