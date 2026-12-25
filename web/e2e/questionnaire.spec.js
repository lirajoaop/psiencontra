import { test, expect } from "./fixtures";

const next = (page) => page.getByRole("button", { name: "Próxima" });
const submit = (page) => page.getByRole("button", { name: "Enviar" });

const retry = (page) => page.getByRole("button", { name: "Tentar novamente" });
const openAnswer = (page) => page.getByPlaceholder("Escreva sua resposta aqui...");

// Collects the session id of each submission and counts the created sessions.
function trackSessions(page) {
  const seen = { created: 0, submitted: [] };
  page.on("request", (req) => {
    if (req.method() !== "POST") return;
    if (req.url().endsWith("/sessions")) seen.created += 1;
    const submission = req.url().match(/\/sessions\/([\w-]+)\/responses$/);
    if (submission) seen.submitted.push(submission[1]);
  });
  return seen;
}

async function answerSimple(page, text) {
  await page.goto("/questionario");
  await page.getByRole("button", { name: /Rápido/ }).click();
  await expect(next(page)).toBeDisabled();
  await page.getByRole("button", { name: "Opção A" }).click();
  await next(page).click();
  await expect(submit(page)).toBeDisabled();
  await openAnswer(page).fill(text);
  await submit(page).click();
}

test("quick questionnaire leads to the result", async ({ page }) => {
  await answerSimple(page, "Gosto de ouvir as pessoas.");
  await expect(page).toHaveURL(/\/resultado\/[\w-]+$/);
  await expect(page.getByRole("heading", { name: "Seu Resultado" })).toBeVisible();
  await expect(page.getByText("Resumo de teste.")).toBeVisible();
  await expect(page.getByText(/Questionário Rápido/)).toBeVisible();
});

test("detailed questionnaire accepts the keyboard", async ({ page }) => {
  await page.goto("/questionario");
  await page.getByRole("button", { name: /Detalhado/ }).click();
  await expect(page.getByText("Afirmação um.")).toBeVisible();
  await page.keyboard.press("4");
  await page.keyboard.press("Enter");
  await expect(page.getByText("Afirmação dois.")).toBeVisible();
  await page.keyboard.press("2");
  await submit(page).click();
  await expect(page.getByText(/Questionário Detalhado/)).toBeVisible();
});

test("a failed analysis keeps the answers for a new attempt", async ({ page }) => {
  await answerSimple(page, "falhar");
  await retry(page).click();
  await expect(openAnswer(page)).toHaveValue("falhar");
  await expect(submit(page)).toBeEnabled();
});

test("a new attempt after a failure reuses the session", async ({ page }) => {
  const seen = trackSessions(page);
  await answerSimple(page, "falhar");
  await retry(page).click();
  await openAnswer(page).fill("Gosto de ouvir as pessoas.");
  await submit(page).click();
  await expect(page.getByText("Resumo de teste.")).toBeVisible();
  expect(seen.created).toBe(1);
  expect(seen.submitted).toHaveLength(2);
  expect(new Set(seen.submitted).size).toBe(1);
  expect(page.url()).toContain(seen.submitted[0]);
});

test("a new attempt opens the result when only the response was lost", async ({ page }) => {
  const seen = trackSessions(page);
  await answerSimple(page, "resposta perdida, com resultado");
  await retry(page).click();
  await submit(page).click();
  await expect(page).toHaveURL(/\/resultado\/[\w-]+$/);
  await expect(page.getByText("Resumo de teste.")).toBeVisible();
  expect(seen.created).toBe(1);
  expect(page.url()).toContain(seen.submitted[0]);
});

test("a new attempt during the analysis says it is still running", async ({ page }) => {
  const seen = trackSessions(page);
  await answerSimple(page, "resposta perdida, em andamento");
  await retry(page).click();
  await submit(page).click();
  await expect(page.getByText(/a análise ainda está em andamento/)).toBeVisible();
  await expect(page).toHaveURL("/questionario");

  // Once the analysis ends, the next attempt opens the result.
  await retry(page).click();
  await submit(page).click();
  await expect(page.getByText("Resumo de teste.")).toBeVisible();
  expect(seen.created).toBe(1);
  expect(new Set(seen.submitted).size).toBe(1);
});

test("a new attempt creates another session when the first one is gone", async ({ page }) => {
  const seen = trackSessions(page);
  await answerSimple(page, "sessao apagada");
  await retry(page).click();
  await openAnswer(page).fill("Gosto de ouvir as pessoas.");
  await submit(page).click();
  await expect(page.getByText("Resumo de teste.")).toBeVisible();
  expect(seen.created).toBe(2);
  expect(new Set(seen.submitted).size).toBe(2);
});
