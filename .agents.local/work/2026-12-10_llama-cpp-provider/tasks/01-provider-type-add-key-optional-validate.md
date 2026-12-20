# Add the llama.cpp provider type: add, key-optional, validate, list

## Parent

PRD: `.agents.local/work/2026-12-10_llama-cpp-provider/PRD.md`

## Type

AFK

## Phase

1 (Go core) with its UI slice from phase 2.

## What to build

A user can add a llama.cpp server as a provider connection through the UI and store it. End-to-end: the new provider type exists as a first-class value (provider-type constant, API-type constant, entry in the custom-provider-type → API-type map); a thin `llm/llamacpp` adapter mirrors `llm/ollama` (Config + New embedding the OpenAI chat service) and speaks plain OpenAI chat-completions; a llama.cpp connection saves with a blank API key; an endpoint not ending in `/v1` is rejected at add time with an error naming llama.cpp; a provided key (llama.cpp `--api-key`) is stored and sent. The UI gains a "llama.cpp" provider-type option, a "Local llama.cpp" preset pointing at `http://localhost:8080/v1`, and an optional key field for the new type. The key-optional rule is expressed once as a single predicate (e.g. `keyOptionalProvider(providerType)`) consulted at every key-gating site, and the `/v1`-suffix validation check is parameterized by provider type rather than hardcoded to ollama. The new type participates in the existing (provider_type, canonical endpoint, key) dedup logic unchanged.

## Acceptance criteria

- [ ] A llama.cpp connection can be added through the UI with a blank key and saved
- [ ] An endpoint not ending in `/v1` is rejected with a message naming llama.cpp
- [ ] A provided key is stored and sent to the server
- [ ] The key-optional rule is one predicate consulted at all gating sites, not scattered string comparisons
- [ ] Adapter unit tests mirror the ollama adapter's tests (request shape, reasoning disablement, image support flag)
- [ ] Manager/validation/discovery tests mirror the ollama manager tests (key-optional acceptance, `/v1` message, duplicate detection)
- [ ] UI preset/label tests extended; type-check, type-check:vue, and lint green
- [ ] Existing ollama behavior unchanged

## Blocked by

None - can start immediately