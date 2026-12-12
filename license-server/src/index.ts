import { handleAdmin } from "./admin";
import { handleClient } from "./client";
import { ApiError, type Env, errorResponse, json } from "./util";

export default {
  async fetch(req: Request, env: Env): Promise<Response> {
    const path = new URL(req.url).pathname;
    try {
      if (path === "/api/health") return json({ ok: true });
      if (path.startsWith("/api/v1/")) {
        if (!env.SIGNING_KEY) throw new ApiError(503, "not_configured", "The license server has no SIGNING_KEY yet.");
        return await handleClient(req, env, path);
      }
      if (path.startsWith("/api/admin")) return await handleAdmin(req, env, path);
      if (path.startsWith("/api/")) throw new ApiError(404, "not_found", "No such endpoint");
      return env.ASSETS.fetch(req);
    } catch (err) {
      if (err instanceof ApiError) return errorResponse(err);
      console.error(err);
      return errorResponse(new ApiError(500, "server_error", "Something went wrong on the license server."));
    }
  },
} satisfies ExportedHandler<Env>;
