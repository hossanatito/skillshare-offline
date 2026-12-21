# Skillshare Offline — Landing Page

Static, SEO-optimized landing page and privacy policy for **Skillshare Offline for Windows**, ready to deploy on **Cloudflare Workers (Static Assets)** or **Cloudflare Pages**.

## Structure

- `public/index.html` — Main landing page (Hero, Interactive App Tour, Features, Dark Mode & Output Layout, Setup Guide, Windows Download, Footer)
- `public/privacy/index.html` — Privacy Policy page (`/privacy/`)
- `public/assets/css/styles.css` — Design system stylesheet (Geist + Geist Mono, light/dark cohesive with the Windows GUI)
- `public/assets/js/main.js` — Light/dark preview toggle, tour tabs, mobile menu, and live GitHub Releases version/download sync
- `public/assets/img/` — Optimized WebP screenshots of the Windows desktop app + SVG/PNG brand icons
- `public/_headers`, `public/robots.txt`, `public/sitemap.xml`, `public/site.webmanifest` — Cloudflare caching, security headers, and SEO metadata
- `wrangler.jsonc` — Cloudflare Workers Static Assets deployment config

## Local Preview

```bash
python3 -m http.server 8765 --directory website/public
```

## Deploy to Cloudflare

### Option 1: Cloudflare Workers (Static Assets) via CLI

```bash
cd website
npx wrangler deploy
```

### Option 2: Cloudflare Git Integration (Workers Builds / Pages)

Connect `hossanatito/skillshare-offline` in the Cloudflare dashboard:
- **Root directory**: `website`
- **Build command**: *(none — pure static assets)*
- **Deploy command** (Workers Builds): `npx wrangler deploy`
- **Build output directory** (Pages): `public`
