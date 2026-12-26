# Route and adapter consume snapshot capabilities

## Parent

PRD: `.agents.local/work/2026-12-25_llamacpp-live-shape/PRD.md`

## Type

AFK

## Phase

2 (Route and adapter consume it)

## What to build

The llama.cpp provider route and adapter consume the honest snapshot metadata
landed by task 01, end-to-end so the picker shows real badges, levels, and
context length.

- Route construction: the snapshot's reasoning levels are passed into the
  llama.cpp adapter config. The tools passthrough and context-length clamping
  already work and are unchanged. The deliberate asymmetry — llama.cpp does
  not get the catalog-exact output-limit lift that ollama gets — is kept.
- Adapter (`llm/llamacpp`): the config gains a `ReasoningLevels
  []ThinkingLevel` field sourced from the snapshot; the hardcoded off…max
  level set is deleted; `ThinkingLevelOff` is always prepended to the
  snapshot levels (off is the absence of reasoning, always available; the
  server's list never names it — that is expected, not a rejection); the
  service-level forced `medium` wire default is removed so an unset
  conversation level sends no `reasoning_effort` at all and the model thinks
  at its server-side default. When the snapshot claims no thinking, reasoning
  stays disabled as today.
- Default reasoning level stays empty on the wire ("empty means the provider
  picks its own default" is the existing contract); the UI shows its "defer
  to the model" sentinel in that case.
- No UI component changes: the picker already renders `supports_tools`,
  `supports_reasoning`, `reasoning_levels`, and context length. For the
  phantom state "thinking claimed but no levels advertised" (a
  self-contradictory wire shape), the existing fallback — offer the
  conventional list minus `max` — is kept.

Ollama paths are untouched: ollama discovery keeps reading its own wire and
its adapter keeps its hardcoded level set.

## Acceptance criteria

- [ ] Adapter levels come from config; `off` is prepended; the hardcoded off…max set is gone
- [ ] No `medium` wire default is sent when no level is chosen; `reasoning_effort` is sent only for a chosen level
- [ ] Snapshot metadata (tools, thinking, levels, context length) surfaces in the model list entry / picker
- [ ] `/model` command accepts exactly the levels a llama.cpp server advertises (plus off)
- [ ] Ollama discovery and adapter tests unchanged and green
- [ ] Full build and Go test suite green

## Blocked by

- Task 01 (`.agents.local/work/2026-12-25_llamacpp-live-shape/tasks/01-discovery-reads-real-wire.md`)

## COMMENTS

- **What was done:** Flowed the snapshot's honest metadata end-to-end into the
  llama.cpp adapter. `llm/llamacpp`: Config gains `ReasoningLevels
  []ThinkingLevel`; the hardcoded off…max level set is deleted;
  `ThinkingLevelOff` is always prepended; the forced `medium` wire default is
  removed (unset conversation level → no `reasoning_effort` on the wire, model
  thinks at its server-side default); no-thinking keeps reasoning disabled.
  `models`: `ServiceConfig.ReasoningLevels` added; `providerEntry` parses the
  snapshot's `reasoning_levels` (skipping unparseable names) into the adapter
  config. Tools passthrough, context-length clamping, and the missing
  catalog-exact output-limit lift are unchanged; ollama untouched; no UI
  changes. TDD vertical slices: adapter (levels-from-config + off prepend,
  no-medium-default, per-level wire values, phantom-state pin → off only,
  no-thinking unchanged), provider route (snapshot levels surface; chosen
  level sent verbatim, unset absent), server model-list (tools/thinking/
  levels/context surface in the model list entry; `/model` accepts exactly
  the advertised levels plus off, rejects minimal/medium/max).
- **Assumptions:**
  - Phantom state ("thinking claimed but no levels advertised"): the task says
    off is *always* prepended AND that the UI's existing conventional-minus-max
    fallback is kept. Implemented the literal spec — the adapter always
    advertises at least off, so a phantom model offers off + the "defer to the
    model" default sentinel; the UI fallback code is preserved unchanged and
    stays reachable for other shapes. Per the PRD, revisit only with live
    evidence if the shape ever appears.
  - `providerEntry` skips unparseable snapshot level names defensively
    (discovery already drops them; one-line guard).
- **DEVIATIONS:**
  - The skill calls for a code-review subagent; no subagent-spawning tool was
    available in this run, so the stewart-code-review Lite checklist was
    applied as a rigorous self-review pass instead (scope creep, Go idioms,
    tests-are-behavior, error handling, correctness; `go build`, `gofmt`,
    `go vet`, and the suites run to verify rather than only reason). Same
    deviation as task 01.
  - No other deviations from the task or PRD.
- **FOLLOW-UPS:**
  - Task 03's live walk should confirm the phantom-state posture if that wire
    shape ever appears live (currently unreachable on the reference server);
    no parked follow-up file created — the PRD's "meet with evidence, not
    speculation" posture covers it.
- **Test command + result:** `go test ./llm/llamacpp ./llm/ollama ./models
  ./modelsources ./modelproviders ./db ./llm ./server` — all pass except the
  server package's known environmental PTY trio. Full `go test ./...` — only
  the five pre-existing environmental failures (claudetool TestIsNoTrailerSet,
  claudetool/browse TestScreencastStartStop, server PTY trio); 39 packages ok,
  no new failures. `gofmt` and `go vet` clean on touched packages.
