// Unit tests for the connect-form constants: the Ollama Cloud endpoint preset
// and the host test behind its required-key gating, and the llama.cpp preset.
// Run with: tsx src/vue/components/customModelConstants.test.ts
import { connectionEndpointPresetsFor, isOllamaCloudEndpoint } from "./customModelConstants";

let passed = 0;
let failed = 0;

function check(name: string, cond: boolean, detail?: unknown) {
  if (cond) {
    passed++;
  } else {
    failed++;
    failures.push(`✗ ${name}${detail !== undefined ? `\n   ${JSON.stringify(detail)}` : ""}`);
  }
}

const failures: string[] = [];

const ollamaPresets = connectionEndpointPresetsFor("ollama");
check(
  "three ollama presets",
  JSON.stringify(ollamaPresets.map((p) => p.url)) ===
    JSON.stringify([
      "http://localhost:11434/v1",
      "http://host.docker.internal:11434/v1",
      "https://ollama.com/v1",
    ]),
  ollamaPresets,
);
check(
  "cloud preset named Ollama Cloud last",
  ollamaPresets[2].name === "Ollama Cloud",
  ollamaPresets[2],
);

const llamaCppPresets = connectionEndpointPresetsFor("llama.cpp");
check(
  "one llama.cpp preset",
  llamaCppPresets.length === 1 &&
    llamaCppPresets[0].name === "Local llama.cpp" &&
    llamaCppPresets[0].url === "http://localhost:8080/v1",
  llamaCppPresets,
);

for (const [endpoint, want] of [
  ["https://ollama.com/v1", true],
  ["https://OLLAMA.com/v1", true],
  ["https://ollama.com/v1/", true],
  ["https://ollama.com/ollama/v1", true],
  ["http://localhost:11434/v1", false],
  ["http://host.docker.internal:11434/v1", false],
  ["http://ollama-test.local:11434/v1", false],
  ["https://ollama.example.test/v1", false],
  ["https://ollama.com:8443/v1", true],
  ["", false],
  ["not a url", false],
] as const) {
  check(
    `isOllamaCloudEndpoint(${JSON.stringify(endpoint)})`,
    isOllamaCloudEndpoint(endpoint) === want,
  );
}

if (failed > 0) {
  console.error(failures.join("\n"));
  process.exit(1);
}
console.log(`customModelConstants: ${passed} passed`);
