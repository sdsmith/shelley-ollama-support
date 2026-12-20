# Workhorse pin: background work stays on the llama.cpp model

## Parent

PRD: `.agents.local/work/2026-12-10_llama-cpp-provider/PRD.md`

## Type

AFK

## Phase

1 (Go core).

## What to build

Background work (titles, summaries) on a llama.cpp conversation stays on that conversation's model — the workhorse pin behaves like a *local* ollama route (host ≠ ollama.com). No host sniffing: llama.cpp has no canonical cloud host to distinguish, so every llama.cpp route pins. Verifiable end-to-end: with a llama.cpp connection as the conversation model, background requests hit only that model.

## Acceptance criteria

- [ ] A pin test mirroring the local-ollama pin test proves background work on a llama.cpp conversation never selects another model
- [ ] No change to existing ollama behavior beyond the shared predicates

## Blocked by

- Task 01 (the provider type must exist)