const BASE = "http://internal.invalid";

// Returns the path when it stays on this site, or "/" for anything else.
export function safeRedirect(target) {
  if (!target || !target.startsWith("/")) return "/";
  try {
    const url = new URL(target, BASE);
    // Normalizing "/.//host" yields "//host", which browsers read as another site.
    if (url.origin !== BASE || url.pathname.startsWith("//")) return "/";
    return url.pathname + url.search + url.hash;
  } catch {
    return "/";
  }
}
