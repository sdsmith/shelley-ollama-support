# Live end-to-end verification against a real llama.cpp server

## Parent

PRD: `.agents.local/work/2026-12-10_llama-cpp-provider/PRD.md`

## Type

HITL — needs the user's live llama.cpp server (or a local `llama-server`) to verify against.

## Phase

3 (Live verification).

## What to build

Build the binary, run it on a separate port with a separate database, and walk the real path through the UI: add the llama.cpp connection, confirm discovery shows the model with its context length, complete a chat round-trip, and confirm request-time errors appear honestly when asking for something the server can't do (tools/images/reasoning). Empirically confirm the wire shape of `/v1/models` and `/props`; if `/props` lacks `n_ctx` on the user's build, context length stays unknown (acceptable). Park any follow-ups discovered here.

## Acceptance criteria

- [ ] Connection added through the UI against the live server
- [ ] Discovery lists the model; context length shown (or gracefully unknown if the server lacks it)
- [ ] Chat round-trip succeeds
- [ ] Request-time errors surface server truth for unsupported capabilities
- [ ] Any deviations or new follow-ups are parked, not silently fixed

## Blocked by

- Task 02 (discovery must work end-to-end)
- Task 03 (workhorse pin must be in)