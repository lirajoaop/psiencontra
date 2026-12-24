import { test, expect } from "./fixtures";

const next = (page) => page.getByRole("button", { name: "Próxima" });
const submit = (page) => page.getByRole("button", { name: "Enviar" });

async function answerSimple(page, openAnswer) {
  await page.goto("/questionario");
  await page.getByRole("button", { name: /Rápido/ }).click();
  await expect(next(page)).toBeDisabled();
  await page.getByRole("button", { name: "Opção A" }).click();
  await next(page).click();
  await expect(submit(page)).toBeDisabled();
  await page.getByPlaceholder("Escreva sua resposta aqui...").fill(openAnswer);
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
  await page.getByRole("button", { name: "Tentar novamente" }).click();
  await expect(page.getByPlaceholder("Escreva sua resposta aqui...")).toHaveValue("falhar");
  await expect(submit(page)).toBeEnabled();
});
