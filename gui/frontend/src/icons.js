// The page's icons: Phosphor's regular weight, read as SVG text when the page
// is built, so the app needs nothing from the network to draw them.

import arrowClockwise from "@phosphor-icons/core/assets/regular/arrow-clockwise.svg?raw";
import arrowCircleDown from "@phosphor-icons/core/assets/regular/arrow-circle-down.svg?raw";
import broom from "@phosphor-icons/core/assets/regular/broom.svg?raw";
import checkCircle from "@phosphor-icons/core/assets/regular/check-circle.svg?raw";
import downloadSimple from "@phosphor-icons/core/assets/regular/download-simple.svg?raw";
import filmStrip from "@phosphor-icons/core/assets/regular/film-strip.svg?raw";
import folderOpen from "@phosphor-icons/core/assets/regular/folder-open.svg?raw";
import gearSix from "@phosphor-icons/core/assets/regular/gear-six.svg?raw";
import info from "@phosphor-icons/core/assets/regular/info.svg?raw";
import linkSimple from "@phosphor-icons/core/assets/regular/link-simple.svg?raw";
import paperclip from "@phosphor-icons/core/assets/regular/paperclip.svg?raw";
import stack from "@phosphor-icons/core/assets/regular/stack.svg?raw";
import stop from "@phosphor-icons/core/assets/regular/stop.svg?raw";
import terminalWindow from "@phosphor-icons/core/assets/regular/terminal-window.svg?raw";
import trash from "@phosphor-icons/core/assets/regular/trash.svg?raw";
import warningCircle from "@phosphor-icons/core/assets/regular/warning-circle.svg?raw";

const ICONS = {
    "arrow-clockwise": arrowClockwise,
    "arrow-circle-down": arrowCircleDown,
    broom,
    "check-circle": checkCircle,
    "download-simple": downloadSimple,
    "film-strip": filmStrip,
    "folder-open": folderOpen,
    "gear-six": gearSix,
    info,
    "link-simple": linkSimple,
    paperclip,
    stack,
    stop,
    "terminal-window": terminalWindow,
    trash,
    "warning-circle": warningCircle,
};

// icon is the markup of one icon, hidden from screen readers: the text next
// to it says what it means.
export function icon(name) {
    const svg = ICONS[name];
    return svg ? svg.replace("<svg ", '<svg class="icon" aria-hidden="true" focusable="false" ') : "";
}

// drawIcons puts the icons in the page's own markup, where it says
// data-icon="name".
export function drawIcons(root = document) {
    for (const el of root.querySelectorAll("i[data-icon]")) {
        el.outerHTML = icon(el.dataset.icon);
    }
}
