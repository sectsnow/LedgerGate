export const clients = ["Codex", "Claude Code", "OpenAI", "Gemini"] as const;
export type Client = (typeof clients)[number];

export function clientAddress(value: string) {
  try {
    const url = new URL(value.trim());
    if (!["http:", "https:"].includes(url.protocol) || url.username || url.password || url.hash || url.search) return "";
    return url.origin + url.pathname.replace(/\/+$/, "").replace(/\/v1(?:beta)?$/, "");
  } catch { return ""; }
}

const shellArg = (value: string) => "'" + value.replaceAll("'", "'\"'\"'") + "'";

export function clientConfig(client: Client, address: string, model: string) {
  const base = clientAddress(address);
  if (!base || !model) return "";
  switch (client) {
    case "Codex":
      return [
        `model = ${JSON.stringify(model)}`,
        'model_provider = "ledgergate"',
        "",
        "[model_providers.ledgergate]",
        'name = "LedgerGate"',
        `base_url = ${JSON.stringify(base + "/v1")}`,
        'wire_api = "responses"',
        'env_key = "LEDGERGATE_API_KEY"',
      ].join("\n");
    case "Claude Code":
      return [
        `export ANTHROPIC_BASE_URL=${shellArg(base)}`,
        'export ANTHROPIC_AUTH_TOKEN="$LEDGERGATE_API_KEY"',
        `claude --model ${shellArg(model)}`,
      ].join("\n");
    case "OpenAI":
      return [
        `curl ${shellArg(base + "/v1/chat/completions")}`,
        '-H "Authorization: Bearer $LEDGERGATE_API_KEY"',
        "-H 'Content-Type: application/json'",
        `-d ${shellArg(JSON.stringify({ model, messages: [{ role: "user", content: "你好" }] }))}`,
      ].join(" \\\n  ");
    case "Gemini":
      return [
        `curl ${shellArg(`${base}/v1beta/models/${encodeURIComponent(model)}:generateContent`)}`,
        '-H "x-goog-api-key: $LEDGERGATE_API_KEY"',
        "-H 'Content-Type: application/json'",
        `-d ${shellArg(JSON.stringify({ contents: [{ role: "user", parts: [{ text: "你好" }] }] }))}`,
      ].join(" \\\n  ");
  }
}
