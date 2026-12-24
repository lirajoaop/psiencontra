const BASE = "http://internal.invalid";

// Returns the path when it stays on this site, or "/" for anything else.
export function safeRedirect(target) {
  if (!target || !target.startsWith("/")) return "/";
  try {
    const url = new URL(target, BASE);
    return url.origin === BASE ? url.pathname + url.search + url.hash : "/";
  } catch {
    return "/";
  }
}
