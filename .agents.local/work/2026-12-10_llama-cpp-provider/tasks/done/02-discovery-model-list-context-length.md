# Discovery: model list + honest context length

## Parent

PRD: `.agents.local/work/2026-12-10_llama-cpp-provider/PRD.md`

## Type

AFK

## Phase

1 (Go core) with its UI slice from phase 2.

## What to build

When a llama.cpp connection is saved, discovery reports its model(s) with honest metadata end-to-end: the model list comes from the generic OpenAI `/v1/models` fetch path (llama.cpp's is plain OpenAI format — no type-specific list parsing, no one-model validation); context length is probed from llama.cpp's native `/props` endpoint (the OpenAI-compatible base minus `/v1`) and stored in the provider snapshot; the model picker shows the discovered context length. The server's "context length comes from discovery rather than models.dev" check becomes a "provider type reports its own metadata" check covering both ollama and llama.cpp. Tools/images/reasoning stay unknown — request-time errors surface them if wrong (no probing).

## Acceptance criteria

- [ ] Discovery against a fake llama.cpp server lists its model from `/v1/models`
- [ ] Context length from `/props` is probed, stored, and shown in the model picker; a server without `n_ctx` degrades gracefully to unknown
- [ ] The metadata check in the server handler covers both ollama and llama.cpp via one "reports its own metadata" predicate
- [ ] Tests mirror the ollama discovery/manager tests; all Go tests green

## Blocked by

- Task 01 (provider type, key-optional rule, and validation must exist)
## COMMENTS

### What was done

Task complete. Discovery of a llama.cpp connection now lists its model(s)
through the generic OpenAI `/v1/models` fetch path (no type-specific list
parsing, no one-model validation) and enriches every listed model with the
context length from llama.cpp's native `/props` endpoint (endpoint minus
`/v1`); the value is stored in the provider snapshot and reaches the model
picker through the server's existing `reportsOwnMetadataAPIType` check
(landed in task 01) as `max_context_tokens`. A `/props` that is missing,
errors, or lacks an integer `n_ctx` degrades gracefully to unknown.

### Assumptions

- The PRD's "no type-specific list parsing" refers to the list shape only;
  the `/props` enrichment needs a provider-type branch (like ollama's) in
  `discover`, which is what `discoverLlamaCpp` is.
- The model picker shows context length via the generic
  `max_context_tokens` path (ChatInterface.vue); no provider-type-specific
  UI was needed, so this task touched no UI files.

### DEVIATIONS

- The generic `/v1/models` path previously sent a bare `Authorization:
  Bearer` header when the key was blank; it now sends no Authorization
  header at all when the key is empty (matching the ollama path). This
  changed header behavior for openai/openai-responses types with blank keys,
  which the manager rejects anyway; no test asserted the old shape.
- Generic discovery entries with an empty `name` now fall back to the model
  ID as the display name (mirroring ollama), so llama.cpp's nameless list
  entries show honest names in the picker.
- The envelope-vs-bare-array response branch in `fetchModelPage` was
  simplified (envelope always parsed; bare-array shape falls back to the
  whole body) to keep one way of doing things; error messages for malformed
  responses are unchanged in substance.
- The models-package tests the task lists already existed in substance: task
  01 landed the providerEntry llama.cpp branch; this task adds dedicated
  tests for it (`models/llamacpp_provider_test.go`).

### FOLLOW-UPS

- Task 03: dedicated workhorse pin tests mirroring workhorse_ollama_test.go
  (pin code already landed in task 01).
- Task 04: live check of llama.cpp's `/props` shape (`n_ctx` may be absent
  → graceful unknown, by design).

### Test command + result

- `go test ./modelproviders/ ./models/ ./llm/...` — all pass.
- `go test ./server/` — failure set identical to the documented sandbox
  baseline (the 10 known environment-incompatible tests); no new failures.
- No `.ts`/`.tsx`/`.vue` changes, so no UI type-check/lint was required.

### Commits

f000a913
