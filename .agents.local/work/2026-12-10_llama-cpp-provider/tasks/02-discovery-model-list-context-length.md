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