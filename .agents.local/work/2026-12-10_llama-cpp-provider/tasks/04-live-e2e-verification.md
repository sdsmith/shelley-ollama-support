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
## COMMENTS

### Status: PARTIAL — pending user's live verification

The orchestrator pre-verified the full backend path against a faithful fake
llama.cpp server (OpenAI /v1 + native /props with n_ctx) on a separate
instance (port 8002, separate DB):

- llama.cpp connection saved with a blank API key (201, model_count=1)
- endpoint not ending in /v1 rejected with "llama.cpp endpoint must end in
  /v1; add /v1 to the base (for example http://127.0.0.1:8080/v1)"
- discovery listed the model with max_context_tokens=4096 from /props
- chat round-trip reached the server; the request-time error surfaced
  honestly ("fake server: tools not supported") because Shelley sends tools
  and the fake rejects them — proving request-time errors carry server truth
- duplicate detection and the workhorse pin are covered by committed tests

The sandbox has no browser binary and the PRD's tailnet host
(evo.tail5997b8.ts.net:19000) is blocked by sandbox network policy, so the
UI walk and the real-server checks remain for the user:

1. Add the llama.cpp connection through the UI (blank key) against the real
   server.
2. Confirm discovery shows the model with its context length (or gracefully
   unknown if /props lacks n_ctx).
3. Complete a chat round-trip.
4. Confirm request-time errors appear honestly for unsupported capabilities
   (tools/images/reasoning).
5. Empirically confirm the wire shape of /v1/models and /props.

Any deviations or new follow-ups discovered here should be parked, not
silently fixed.
