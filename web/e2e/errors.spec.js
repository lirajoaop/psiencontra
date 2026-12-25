import { test, expect, login } from "./fixtures";

const BACKEND_TEXT = "backend message";
const NETWORK = /Não foi possível conectar ao servidor/;
const RATE_LIMIT = /Aguarde um minuto/;

// Makes the matching requests fail with a status, or with no response at all.
async function failWith(page, url, failure) {
  await page.route(url, (route) =>
    failure === "network"
      ? route.abort()
      : route.fulfill({
          status: failure,
          contentType: "application/json",
          headers: {
            "access-control-allow-origin": new URL(page.url()).origin,
            "access-control-allow-credentials": "true",
          },
          body: JSON.stringify({ error: BACKEND_TEXT }),
        }),
  );
}

async function expectError(page, text) {
  await expect(page.getByText(text)).toBeVisible();
  await expect(page.getByText(/backend message|failed|error|HTTP/i)).toHaveCount(0);
}

const QUESTIONS_URL = "**/api/v1/questions?*";
for (const [failure, text] of [[500, /carregar as perguntas/], [429, RATE_LIMIT], ["network", NETWORK]]) {
  test(`questions: a failed load (${failure}) can be tried again`, async ({ page }) => {
    await page.goto("/questionario");
    await failWith(page, QUESTIONS_URL, failure);
    await page.getByRole("button", { name: /Rápido/ }).click();
    await expectError(page, text);

    // Still failing: the error comes back instead of a blank page.
    await page.getByRole("button", { name: "Tentar novamente" }).click();
    await expectError(page, text);

    await page.unroute(QUESTIONS_URL);
    await page.getByRole("button", { name: "Tentar novamente" }).click();
    await expect(page.getByText("Pergunta objetiva?")).toBeVisible();
  });
}

for (const [failure, text] of [[500, /enviar suas respostas/], [429, /Muitos envios/], ["network", NETWORK]]) {
  test(`submission: failure ${failure} keeps the answers`, async ({ page }) => {
    await page.goto("/questionario");
    await page.getByRole("button", { name: /Rápido/ }).click();
    await page.getByRole("button", { name: "Opção A" }).click();
    await page.getByRole("button", { name: "Próxima" }).click();
    await page.getByPlaceholder("Escreva sua resposta aqui...").fill("Minha resposta.");
    await failWith(page, "**/responses", failure);
    await page.getByRole("button", { name: "Enviar" }).click();
    await expectError(page, text);
    await expect(page.getByText(/mantidas nesta página/)).toBeVisible();
    await page.getByRole("button", { name: "Tentar novamente" }).click();
    await expect(page.getByPlaceholder("Escreva sua resposta aqui...")).toHaveValue("Minha resposta.");
  });
}

for (const [failure, text] of [
  [400, /Não encontramos este resultado/],
  [404, /Não encontramos este resultado/],
  [429, RATE_LIMIT],
  [500, /carregar o resultado/],
]) {
  test(`result: failure ${failure}`, async ({ page }) => {
    await page.goto(`/resultado/status-${failure}`);
    await expectError(page, text);
  });
}

test("result: network failure", async ({ page }) => {
  await failWith(page, "**/status-500/result", "network");
  await page.goto("/resultado/status-500");
  await expectError(page, NETWORK);
});

const HISTORY_URL = "**/api/v1/user/sessions";
for (const [failure, text] of [
  [401, /Seu acesso expirou/],
  [429, RATE_LIMIT],
  [500, /carregar seu histórico/],
  ["network", NETWORK],
]) {
  test(`history: failure ${failure}`, async ({ page }) => {
    await page.goto("/entrar?redirect=/historico");
    await failWith(page, HISTORY_URL, failure);
    await login(page);
    await expect(page).toHaveURL("/historico");
    await expectError(page, text);

    // An expired access leads to the login; the other failures can be retried.
    await page.unroute(HISTORY_URL);
    if (failure === 401) {
      await page.getByRole("button", { name: "Entrar", exact: true }).click();
      await expect(page).toHaveURL("/entrar?redirect=/historico");
      await login(page);
    } else {
      await page.getByRole("button", { name: "Tentar novamente" }).click();
    }
    await expect(page.getByText(/Humanis/).first()).toBeVisible();
  });
}

for (const [failure, text] of [
  [400, /Confira os dados/],
  [409, /já está em uso/],
  [429, RATE_LIMIT],
  [500, /criar sua conta/],
  ["network", NETWORK],
]) {
  test(`sign-up: failure ${failure}`, async ({ page }) => {
    await page.goto("/cadastro");
    await failWith(page, "**/auth/register", failure);
    await page.getByLabel("E-mail").fill("ana@example.com");
    await page.getByLabel("Senha").fill("senha-de-teste");
    await page.getByRole("button", { name: "Criar conta" }).click();
    await expectError(page, text);
  });
}
