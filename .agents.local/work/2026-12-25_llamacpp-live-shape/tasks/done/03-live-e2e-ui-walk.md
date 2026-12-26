# Live e2e + UI walk

## Parent

PRD: `.agents.local/work/2026-12-25_llamacpp-live-shape/PRD.md`

## Type

HITL

Needs the live llama.cpp server (`http://evo.tail5997b8.ts.net:19000/v1`, one
GGUF model, no API key, `n_ctx` 1048576, tools supported, reasoning levels
low/high/xhigh with minimal/medium/max rejected, no vision) reachable for the
manual walk.

## Phase

3 (Live e2e + UI walk)

## What to build

Manual verification against the real llama.cpp server that the picker and chat
path tell the truth. This completes the unfinished live-e2e UI walk from the
previous PRD's (`2026-12-10_llama-cpp-provider`) task 04.

Walk with the UI (per project convention, run a separate Shelley instance on
a different port with a separate database, and use browser tools):

- Refresh the existing llama.cpp connection; the picker shows honest
  metadata: context length 1048576, no false "no tools" badge (tools
  supported), reasoning-effort section visible with low/high/xhigh plus off.
- Chat round-trips at each advertised reasoning level (low, high, xhigh, off).
- With no reasoning level chosen, the request carries no `reasoning_effort`
  (the model thinks at its server-side default) — verify on the wire or
  server side, not just in the UI.

## Acceptance criteria

- [x] Connection refresh shows honest metadata in the picker (context length, tools badge absent, reasoning levels low/high/xhigh + off)
- [x] Chat round-trips at each advertised reasoning level
- [x] No `reasoning_effort` on the wire when no level is chosen
- [x] Findings recorded in this task file; any deviation from the PRD's wire contract noted with evidence

## Blocked by

- Task 02 (`.agents.local/work/2026-12-25_llamacpp-live-shape/tasks/02-route-adapter-consume.md`)

## Findings (live walk, 2026-12-26)

Walked against the live server `http://evo.tail5997b8.ts.net:19000` (one model,
`/models/Qwen4-35B-A3B-GSQ-RCO-Q3_K-00001-of-00002.gguf`) through a separate
Shelley instance (`:8002`, fresh DB `/tmp/shelley-walk.db`), with all upstream
traffic captured by a logging reverse proxy (`127.0.0.1:9099` → live server).

**No deviation from the PRD's wire contract.** Evidence per criterion:

1. **Honest metadata on refresh.** `GET /api/models` returns for the model:
   `max_context_tokens: 1048576` (from `/props` `default_generation_settings.n_ctx`),
   `supports_tools: true`, `supports_reasoning: true`,
   `reasoning_levels: ["off","low","high","xhigh"]`, `supports_images: false`.
   Picker DOM: **no** "no tools" badge (the badge is gated on
   `supports_tools === false`), and a REASONING EFFORT section with pills
   `auto / off / low / high / xhigh` — no `minimal`/`medium`/`max`. The
   per-connection refresh (`POST /api/model-providers/{id}/refresh`)
   re-probed `/v1/models` + `/props` on the wire and the metadata stayed
   honest. (Context length is consumed by the UI's context-usage tracking —
   the status readout shows usage against the known window; it is not rendered
   as literal picker text, consistent with the PRD's "no UI changes".)

2. **Chat round-trips at each advertised level.** One conversation, effort
   switched per turn; every turn returned a reply (model reasoning shown with
   💭 + answer): auto→`ok`, off→`A`, low→`B`, high→`C`, xhigh→`D`.

3. **No `reasoning_effort` when no level is chosen — wire-verified.** With the
   effort pill on `auto` (unset), the main chat completion (`stream: true`,
   captured request body) carried **no** `reasoning_effort` field at all; the
   model still thought at its server-side default (💭 reasoning present).
   Captured wire values per level: auto→*(absent)*, off→`"none"`,
   low→`"low"`, high→`"high"`, xhigh→`"xhigh"`. The turn-end follow-up
   requests track the conversation's chosen level identically.

### Observations (not deviations)

- **Slug / title generation** (workhorse service) sends
  `reasoning_effort: "none"` — the workhorse intentionally disables reasoning
  for background tasks (pre-existing design, `GetWorkhorseServiceWithoutReasoning`),
  independent of the conversation's effort.
- **Chapter index** (`server/chapter_index.go`) requests
  `ThinkingLevel: llm.ThinkingLevelMedium`, but this server rejects `medium`.
  `clampKnownReasoningEffort` resolves it against the exact snapshot level set
  `[off,low,high,xhigh]` → `low`, which the server accepts (200). Graceful
  degradation, and a direct benefit of task 02 supplying the server's exact
  levels (previously a forced/`medium`-capable set could put a rejected value
  on the wire).
- **Phantom state** (thinking claimed, no levels advertised) did not occur
  live — this server advertises levels — so task 02's posture note is moot here.

### Environment notes (walk infrastructure)

- Wire capture needed a reverse proxy with an explicit upstream `Host` header:
  the sandbox egress proxy (`gateway.docker.internal:3128`) routes on the
  request `Host`, so preserving the incoming `Host: 127.0.0.1:9099` made it
  dial itself (502). Setting `Host` to the upstream fixed it.
- Browser tooling required installing chromium and symlinking
  `/usr/local/bin/google-chrome`; apt was unblocked by removing the broken
  `emacs-nox`, purging `libgccjit0` (conflicted with the custom
  `gcc-14-base +dhi9`), and `--fix-broken` for `libasound2t64`.
- Live server may not stay up; nothing in the repo's tests depends on it.
