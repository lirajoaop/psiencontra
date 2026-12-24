import { test, expect, login } from "./fixtures";

test("login shows the user, lists the history and logs out", async ({ page }) => {
  await page.goto("/entrar");
  await login(page);
  await expect(page).toHaveURL("/");
  await page.getByRole("button", { name: "Menu do usuário" }).click();
  await page.getByRole("button", { name: "Meu histórico" }).click();
  await expect(page).toHaveURL("/historico");
  await expect(page.getByText(/Humanis/).first()).toBeVisible();
  await page.goto("/");
  await page.getByRole("button", { name: "Menu do usuário" }).click();
  await page.getByRole("button", { name: "Sair" }).click();
  await expect(page.getByRole("button", { name: "Entrar" })).toBeVisible();
  expect(await page.evaluate(() => localStorage.getItem("psiencontra_auth"))).toBeNull();
});

test("wrong password shows an error", async ({ page }) => {
  await page.goto("/entrar");
  await page.getByLabel("E-mail").fill("ana@example.com");
  await page.getByLabel("Senha").fill("outra-senha");
  await page.getByRole("button", { name: "Entrar", exact: true }).click();
  await expect(page.getByText("E-mail ou senha incorretos.")).toBeVisible();
});

test("login returns to the requested page", async ({ page }) => {
  await page.goto("/entrar?redirect=/privacidade");
  await login(page);
  await expect(page).toHaveURL("/privacidade");
});

for (const target of ["https://example.com", "//example.com", "/.//example.com", "/\\example.com", "javascript:alert(1)"]) {
  test(`login ignores the external redirect ${target}`, async ({ page }) => {
    await page.goto(`/entrar?redirect=${encodeURIComponent(target)}`);
    await login(page);
    await expect(page).toHaveURL("/");
  });
}

test("the Google callback stores the token and cleans the URL", async ({ page }) => {
  await page.goto("/auth/callback#token=stub-token");
  await expect(page).toHaveURL("/");
  await expect(page.getByRole("button", { name: "Menu do usuário" })).toBeVisible();
});
