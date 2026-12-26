// Minimal in-memory API with the same routes and shapes the frontend uses.
import http from "node:http";
import { randomUUID } from "node:crypto";

const { PORT = "8099", WEB_ORIGIN = "http://localhost:3199" } = process.env;

const USER = { id: "u1", name: "Ana Teste", email: "ana@example.com" };
const PASSWORD = "senha-de-teste";
const TOKEN = "stub-token";

const APPROACHES = {
  psicanalise: 40, fenomenologia: 55, comportamental: 30, tcc: 62,
  junguiana: 48, gestalt: 70, socio_historica: 35, humanismo: 88,
};
const FIELDS = {
  clinica: 82, organizacional: 30, escolar: 44, social: 61, saude: 58,
  juridica: 22, esporte: 35, neuropsicologia: 40, psicometria: 18,
};

const QUESTIONS = {
  simple: [
    {
      id: 1, type: "multiple_choice", block: "approaches", text: "Pergunta objetiva?",
      options: [{ label: "Opção A", value: "a" }, { label: "Opção B", value: "b" }],
    },
    { id: 2, type: "open_ended", block: "reflection", text: "Pergunta aberta?" },
  ],
  detailed: [
    { id: 101, type: "likert", block: "approaches", text: "Afirmação um." },
    { id: 102, type: "likert", block: "fields", text: "Afirmação dois." },
  ],
};

const details = (scores) =>
  Object.fromEntries(Object.entries(scores).map(([k, score]) => [k, { score, description: `Descrição de ${k}.` }]));

// id -> { type, state }, where state is undefined, "running" or "done".
const sessions = new Map();

function result(id) {
  return {
    id: 1, session_id: id,
    approach_scores: APPROACHES, field_scores: FIELDS,
    approach_details: details(APPROACHES), field_details: details(FIELDS),
    explanation: "Resumo de teste.", ai_provider: "gemini",
    questionnaire_type: sessions.get(id)?.type ?? "simple",
  };
}

async function readJson(req) {
  let raw = "";
  for await (const chunk of req) raw += chunk;
  return raw ? JSON.parse(raw) : {};
}

http
  .createServer(async (req, res) => {
    const send = (status, body) => {
      res.writeHead(status, {
        "content-type": "application/json",
        "access-control-allow-origin": WEB_ORIGIN,
        "access-control-allow-credentials": "true",
        "access-control-allow-headers": "content-type,authorization",
        "access-control-allow-methods": "GET,POST,OPTIONS",
      });
      res.end(body === undefined ? "" : JSON.stringify(body));
    };
    // Cuts the connection in the middle of the body. The headers go first because
    // browsers silently resend a request that got no response at all.
    const drop = () => {
      res.writeHead(200, {
        "content-type": "application/json",
        "content-length": "100",
        "access-control-allow-origin": WEB_ORIGIN,
        "access-control-allow-credentials": "true",
      });
      res.write("{", () => res.destroy());
    };
    if (req.method === "OPTIONS") return send(204);

    const url = new URL(req.url, "http://stub");
    const path = url.pathname.replace("/api/v1", "");
    const authed = req.headers.authorization === `Bearer ${TOKEN}`;
    const session = path.match(/^\/sessions\/([\w-]+)\/(\w+)$/);

    if (path === "/health") return send(200, { status: "ok" });
    if (path === "/questions") return send(200, { data: QUESTIONS[url.searchParams.get("type")] ?? QUESTIONS.simple });
    if (path === "/sessions" && req.method === "POST") {
      const id = randomUUID();
      sessions.set(id, { type: (await readJson(req)).questionnaire_type });
      return send(200, { data: { id } });
    }
    if (session?.[2] === "responses") {
      const { responses } = await readJson(req);
      const stored = sessions.get(session[1]);
      if (!stored) return send(404, { error: "session not found" });
      if (stored.state === "running") return send(409, { error: "submission already in progress" });
      if (stored.state === "done") return send(409, { error: "session already has a result" });
      if (responses.length !== QUESTIONS[stored.type]?.length) return send(400, { error: "invalid responses" });

      // Some answers trigger a failure.
      const has = (answer) => responses.some((r) => r.answer_value === answer);
      if (has("falhar")) return send(502, { error: "analysis failed" });
      if (has("sessao apagada")) {
        sessions.delete(session[1]);
        return send(404, { error: "session not found" });
      }
      stored.state = has("resposta perdida, em andamento") ? "running" : "done";
      if (has("resposta perdida, em andamento") || has("resposta perdida, com resultado")) return drop();
      return send(200, { data: result(session[1]) });
    }
    if (session?.[2] === "result") {
      // The id "status-<code>" forces a failure, also for the server-side fetch.
      const forced = session[1].match(/^status-(\d{3})$/);
      if (forced) return send(Number(forced[1]), { error: "backend message" });
      const stored = sessions.get(session[1]);
      if (stored && stored.state !== "done") {
        // A running analysis finishes after the first lookup.
        if (stored.state === "running") stored.state = "done";
        return send(404, { error: "result not found" });
      }
      return send(200, { data: result(session[1]) });
    }
    if (session?.[2] === "claim") return authed ? send(200, { data: { claimed: true } }) : send(401, { error: "unauthorized" });
    if (path === "/auth/login") {
      const { email, password } = await readJson(req);
      if (email !== USER.email || password !== PASSWORD) return send(401, { error: "invalid credentials" });
      return send(200, { data: { user: USER, token: TOKEN } });
    }
    if (path === "/auth/me") return send(200, { data: authed ? USER : null });
    if (path === "/auth/logout") return send(200, { data: { ok: true } });
    if (path === "/user/sessions") {
      if (!authed) return send(401, { error: "unauthorized" });
      return send(200, {
        data: [{ id: "s1", created_at: "2026-12-01T12:00:00Z", questionnaire_type: "simple", approach_scores: APPROACHES, field_scores: FIELDS }],
      });
    }
    return send(404, { error: "not found" });
  })
  .listen(Number(PORT));
