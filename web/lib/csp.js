const API_ORIGIN = new URL(
  process.env.NEXT_PUBLIC_API_URL || "http://localhost:8080/api/v1",
).origin;

const isDev = process.env.NODE_ENV === "development";

export function buildCsp(nonce) {
  return [
    "default-src 'self'",
    // React uses eval in development only.
    `script-src 'self' 'nonce-${nonce}' 'strict-dynamic'${isDev ? " 'unsafe-eval'" : ""}`,
    // Emotion and Framer Motion write inline styles.
    "style-src 'self' 'unsafe-inline'",
    // Google profile pictures; data and blob for the QR code and shared images.
    "img-src 'self' data: blob: https://*.googleusercontent.com",
    "font-src 'self'",
    `connect-src 'self' ${API_ORIGIN}${isDev ? " ws:" : ""}`,
    "object-src 'none'",
    "base-uri 'self'",
    "form-action 'self'",
    "frame-ancestors 'none'",
  ].join("; ");
}
