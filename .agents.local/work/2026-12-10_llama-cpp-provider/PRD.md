# PRD: llama.cpp provider support

## Problem Statement

A user runs a llama.cpp `llama-server` exposing an OpenAI v1-compatible API
(e.g. `http://evo.tail5997b8.ts.net:19000`, no API key, one model per server).
Shelley has no provider type for it. The closest existing type — `openai` —
rejects connections with a blank API key, and the workhorse pin that keeps
local-server background work from leaking to cloud models does not apply, so a
user who points a custom openai-type connection at a llama.cpp server gets
errors or unwanted fallback behavior.

## Solution

A new provider type, `llama.cpp`, that mirrors the existing `ollama` provider
type end to end: it appears in the model-provider management UI, accepts a
blank API key, discovers the server's single model through the OpenAI-compatible
`/v1/models` list (enriched with context length from llama.cpp's native
`/props`), speaks plain OpenAI chat-completions through a new thin adapter, and
pins workhorse/background work to the conversation model like local ollama.

## User Stories

1. As a user with a local llama.cpp server, I want to add it as a provider connection so that its model appears in Shelley's model list.
2. As a user with a llama.cpp server, I want the API key field to be optional so that I am not forced to invent a dummy key for a server that does not authenticate.
3. As a user with a llama.cpp server, I want a "Local llama.cpp" endpoint preset so that I do not have to remember the default port.
4. As a user, I want the endpoint validation error to name llama.cpp's `/v1` requirement so that I know exactly what to fix.
5. As a user, I want discovery to report the server's single model with its context length so that the model list shows honest metadata.
6. As a user, I want background work (titles, summaries) on a llama.cpp conversation to stay on that conversation's model so that nothing leaves my server.
7. As a user, I want tools/images/reasoning to work when my llama.cpp model supports them so that I am not locked out of features.
8. As a user, I want a request-time error when I ask a llama.cpp model for something it cannot do so that I learn the truth from the server, not from Shelley's guess.
9. As a user, I want a llama.cpp connection to be editable and deletable like any other provider connection.
10. As a user, I want the provider connection list to label a llama.cpp connection honestly so that I can tell it apart from an ollama one.
11. As a user with a keyed llama.cpp server (`--api-key`), I want a provided key stored and sent so that I can use authentication if I choose.
12. As a user, I want the model picker to show the llama.cpp model with its discovered context length so that I choose knowingly.
13. As a developer, I want the key-optional rule expressed as one predicate so that future local-server provider types are one line, not scattered string comparisons.
14. As a developer, I want the "reports its own metadata" checks to cover both ollama and llama.cpp so that context-length handling stays uniform.
15. As a user, I want a llama.cpp endpoint that does not end in `/v1` to be rejected with a clear message so that I fix it at add time, not at chat time.

## Implementation Decisions

1. **New provider type `llama.cpp`** — a distinct `provider_type`, parallel to `ollama`. Not a generalized "openai-compatible" type; not plain `openai` (which would change key rules and workhorse semantics for existing routes).
2. **Endpoint convention** — the stored endpoint ends in `/v1`, same as ollama. The `/v1`-suffix validation check is parameterized by provider type so its error message names the type correctly ("llama.cpp endpoint must end in /v1; ...").
3. **API key optional** — for `llama.cpp` the key is always optional at all three gating sites (manager Check/Create, `candidate()`, UI form). Implemented as one predicate (e.g. `keyOptionalProvider(providerType)`) consulted everywhere instead of `== "ollama"` string checks. A provided key is stored and sent (llama.cpp supports `--api-key`; an ignored header is harmless).
4. **Discovery** — the model list comes from the generic OpenAI `/models` fetch path (llama.cpp's `/v1/models` is plain OpenAI format); no type-specific list parsing, no one-model validation. Context length is probed from llama.cpp's native `/props` endpoint (the OpenAI-compatible base minus `/v1`) and stored in the provider snapshot. Tools/images/reasoning are not probed; they stay unknown and surface as request-time errors if wrong.
5. **Workhorse pin** — a llama.cpp route pins background work to the conversation model, like a *local* ollama route (host ≠ ollama.com). No host sniffing: llama.cpp has no canonical cloud host to distinguish.
6. **Adapter** — new package `llm/llamacpp` with `Config` + `New(cfg) *Service`, embedding `oai.Service` exactly as `llm/ollama` does. New `APITypeLlamaCpp` and `ProviderLlamaCpp` constants; entry in the custom-provider-type → API-type map.
7. **Metadata check generalization** — the `APIType == APITypeOllama` check in the server's model-list handler (context length from discovery rather than models.dev) becomes a "provider type reports its own metadata" check covering both `ollama` and `llama.cpp`.
8. **UI** — new provider-type option labelled "llama.cpp" in the connection form; endpoint preset "Local llama.cpp" → `http://localhost:8080/v1` (llama-server's default port); key field optional for the new type; TypeScript unions extended. The user's tailnet host is NOT hardcoded in shipped presets.
9. **Duplicate/identity rules** — unchanged: a provider is identified by (provider_type, canonical endpoint, API key); the new type participates in the same dedup logic.

### Architectural Decision Records

None. No decision in this feature is hard-to-reverse, surprising-without-context, and the product of a real trade-off against documented alternatives — it is a faithful parallel of an existing, validated pattern. (Grill session notes: `.agents.local/grill-session/llama-cpp-provider.md`.)

## Testing Decisions

Good tests here exercise external behavior only: given a fake upstream server, what does Shelley store, discover, validate, and send — never internal call sequences.

- **`llm/llamacpp`** — adapter unit tests mirroring `llm/ollama/ollama_test.go`: request shape, reasoning disablement, image support flag.
- **`modelproviders`** — discovery and validation tests mirroring `ollama_manager_test.go` / `ollama_discovery_test.go`: key-optional acceptance, `/v1` validation message, `/v1/models` list parsing, `/props` context-length enrichment, duplicate detection.
- **`models`** — workhorse pin test mirroring the local-ollama pin test: background work on a llama.cpp conversation stays on it.
- **UI** — extend the existing `customModelConstants.test.ts` pattern for the new type's presets/labels.
- **Live** — end-to-end against a real llama.cpp server (the user's tailnet host or a local `llama-server`) via a built binary on a separate port: add connection → discovery shows the model → chat works.

## Phases

1. **Go core** — `models/` constants (`ProviderLlamaCpp`, `APITypeLlamaCpp`, custom-type map), workhorse pin, `llm/llamacpp` adapter, `modelproviders/` type acceptance + key predicate + validation + discovery (`/models` list, `/props` context probe), `server/` metadata check. All Go tests green.
2. **UI** — provider-type option, preset, key-optional rule, type unions; `type-check`, `type-check:vue`, lint green.
3. **Live verification** — build, run on a separate port/database, add the llama.cpp connection through the UI, confirm discovery, context length, and a chat round-trip.

## Out of Scope

- Per-capability *selection* UI for provider-connection routes (parked follow-up; would benefit ollama too).
- Workhorse policy-table refactor (parked; only if it lands trivially).
- Generalizing "openai-compatible" across provider types.
- Any change to existing ollama behavior beyond the shared predicates.
- Streaming-specific llama.cpp quirks beyond what the OpenAI chat adapter already handles.

## Further Notes

- The sandbox blocked direct network access to `evo.tail5997b8.ts.net:19000` during the grill; the wire shape of `/v1/models` and `/props` was not empirically confirmed. Phase 3 verifies against the live server; if `/props` lacks `n_ctx` on the user's build, context length stays unknown (graceful).
- Vocabulary lives in `CONTEXT.local.md` (provider connection, provider type, API type, capabilities, workhorse pin).
