import { test as base, expect } from "@playwright/test";

// Fails any test whose page logs a CSP violation or throws.
export const test = base.extend({
  page: async ({ page }, runTest) => {
    const problems = [];
    page.on("console", (msg) => {
      if (/Content Security Policy/i.test(msg.text())) problems.push(msg.text());
    });
    page.on("pageerror", (err) => problems.push(err.message));
    await runTest(page);
    expect(problems).toEqual([]);
  },
});

export { expect };

export async function login(page) {
  await page.getByLabel("E-mail").fill("ana@example.com");
  await page.getByLabel("Senha").fill("senha-de-teste");
  await page.getByRole("button", { name: "Entrar", exact: true }).click();
}
