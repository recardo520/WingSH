const releases = "https://github.com/recardo520/WingSH/releases";
const latest = "/latest/download/wingsh-update.json";
const versioned = /^\/download\/v(\d{1,9}\.\d{1,9}\.\d{1,9})\/(?:WingSH-\1-(?:macos-(?:arm64|x64)\.dmg|windows-x64-Setup\.exe|linux-(?:amd64|arm64)\.(?:AppImage|deb|rpm))|wingsh-update\.json|SHA256SUMS\.txt)$/;
const assetHosts = new Set([
  "release-assets.githubusercontent.com",
  "objects.githubusercontent.com",
  "github-releases.githubusercontent.com",
]);

function failure(status) {
  return new Response(null, { status, headers: { "Cache-Control": "no-store" } });
}

async function github(path) {
  let url = new URL(releases + path);
  for (let i = 0; i < 4; i++) {
    const response = await fetch(url, {
      redirect: "manual",
      headers: { "User-Agent": "WingSH-Downloads", "Accept-Encoding": "identity" },
    });
    if (![301, 302, 303, 307, 308].includes(response.status)) return response;
    await response.body?.cancel();
    const location = response.headers.get("Location");
    if (!location) break;
    url = new URL(location, url);
    if (url.protocol !== "https:" || url.username || url.password || url.port) break;
    if (assetHosts.has(url.hostname)) continue;
    // GitHub resolves latest to a versioned release before redirecting to the blob.
    if (url.origin !== "https://github.com" ||
        !url.pathname.startsWith("/recardo520/WingSH/releases/") ||
        !versioned.test(url.pathname.slice("/recardo520/WingSH/releases".length)) ||
        !url.pathname.endsWith("/" + path.split("/").pop())) break;
  }
  throw new Error("Invalid release redirect");
}

export default {
  async fetch(request) {
    const { pathname, search } = new URL(request.url);
    if (request.method !== "HEAD" && request.method !== "GET") return failure(405);
    if (search || (pathname !== latest && !versioned.test(pathname))) return failure(404);
    let source;
    try {
      source = await github(pathname);
    } catch {
      return failure(502);
    }
    if (source.status !== 200 || source.headers.get("Content-Type")?.includes("text/html")) {
      await source.body?.cancel();
      return failure(source.status === 404 ? 404 : 502);
    }

    const name = pathname.split("/").pop();
    const headers = new Headers({
      "Content-Disposition": 'attachment; filename="' + name + '"',
      "Content-Type": name.endsWith(".json") ? "application/json" : "application/octet-stream",
      "Cache-Control": pathname === latest ? "public, max-age=60" : "public, max-age=86400",
      "X-Content-Type-Options": "nosniff",
    });
    for (const key of ["Content-Length", "Last-Modified", "ETag", "Accept-Ranges"]) {
      const value = source.headers.get(key);
      if (value) headers.set(key, value);
    }
    // Workers Cache fills from a full stream and serves byte ranges itself.
    if (request.method === "HEAD") {
      await source.body?.cancel();
      return new Response(null, { headers });
    }
    return new Response(source.body, { headers });
  },
};
