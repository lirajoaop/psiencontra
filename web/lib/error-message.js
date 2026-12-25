const DEFAULTS = {
  network: "Não foi possível conectar ao servidor. Verifique sua conexão e tente novamente.",
  429: "Muitas solicitações em sequência. Aguarde um minuto e tente novamente.",
  other: "Algo deu errado. Tente novamente em instantes.",
};

// Picks the text for an API failure by HTTP status. An undefined status means
// the request got no usable response. `messages` overrides the defaults and
// uses the same keys: a status, "network" or "other".
export function errorMessage(status, messages = {}) {
  const texts = { ...DEFAULTS, ...messages };
  return texts[status ?? "network"] ?? texts.other;
}
