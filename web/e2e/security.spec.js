import { test, expect } from "./fixtures";

const PAGES = ["/", "/questionario", "/entrar", "/cadastro", "/privacidade", "/resultado/11111111-1111-1111-1111-111111111111", "/nao-existe"];

for (const path of PAGES) {
  test(`${path} sends security headers and runs its scripts`, async ({ page }) => {
    const headers = (await page.goto(path)).headers();
    expect(headers["content-security-policy"]).toMatch(/script-src 'self' 'nonce-[^']+' 'strict-dynamic';/);
    expect(headers["x-content-type-options"]).toBe("nosniff");
    expect(headers["x-frame-options"]).toBe("DENY");
    expect(headers["referrer-policy"]).toBe("strict-origin-when-cross-origin");
    // The theme provider renders the page only after hydration.
    await expect(page.locator("main, h1").first()).toBeVisible();
  });
}

test("each response has its own nonce", async ({ request }) => {
  const nonce = async () => (await request.get("/")).headers()["content-security-policy"].match(/'nonce-([^']+)'/)[1];
  expect(await nonce()).not.toBe(await nonce());
});

test("an injected inline script does not run", async ({ browser, baseURL }) => {
  const page = await browser.newPage({ baseURL });
  await page.goto("/");
  await expect(page.locator("h1").first()).toBeVisible();
  await page.evaluate(() => {
    const el = document.createElement("div");
    el.innerHTML = '<img src="x:" onerror="window.__xss = true">';
    document.body.append(el);
  });
  await page.waitForTimeout(300);
  expect(await page.evaluate(() => window.__xss)).toBeUndefined();
  await page.close();
});
