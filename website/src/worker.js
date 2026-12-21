const RAW_BASE =
  "https://raw.githubusercontent.com/hossanatito/skillshare-offline/master/website/public";

const SECURITY_HEADERS = {
  "X-Content-Type-Options": "nosniff",
  "X-Frame-Options": "DENY",
  "Referrer-Policy": "strict-origin-when-cross-origin",
  "Permissions-Policy": "camera=(), microphone=(), geolocation=()",
};

const MIME_BY_EXT = {
  ".webp": "image/webp",
  ".png": "image/png",
  ".svg": "image/svg+xml",
  ".jpg": "image/jpeg",
  ".jpeg": "image/jpeg",
};

function withHeaders(response, extra) {
  const headers = new Headers(response.headers);
  for (const [key, value] of Object.entries(extra)) {
    headers.set(key, value);
  }
  return new Response(response.body, {
    status: response.status,
    statusText: response.statusText,
    headers,
  });
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);

    // Try Cloudflare Workers Static Assets first
    if (env.ASSETS) {
      const assetRes = await env.ASSETS.fetch(request);
      if (assetRes.status !== 404) {
        const isStaticAsset = url.pathname.startsWith("/assets/");
        return withHeaders(assetRes, {
          ...SECURITY_HEADERS,
          ...(isStaticAsset
            ? { "Cache-Control": "public, max-age=31536000, immutable" }
            : {}),
        });
      }
    }

    // Edge-cached fallback for binary images in /assets/img/
    if (url.pathname.startsWith("/assets/img/")) {
      const ext = url.pathname.slice(url.pathname.lastIndexOf(".")).toLowerCase();
      const contentType = MIME_BY_EXT[ext];
      if (contentType) {
        const upstream = await fetch(`${RAW_BASE}${url.pathname}`, {
          cf: { cacheTtl: 86400, cacheEverything: true },
        });
        if (upstream.ok) {
          return new Response(upstream.body, {
            status: 200,
            headers: {
              ...SECURITY_HEADERS,
              "Content-Type": contentType,
              "Cache-Control": "public, max-age=31536000, immutable",
            },
          });
        }
      }
    }

    return new Response("Not Found", {
      status: 404,
      headers: { ...SECURITY_HEADERS, "Content-Type": "text/plain; charset=utf-8" },
    });
  },
};
