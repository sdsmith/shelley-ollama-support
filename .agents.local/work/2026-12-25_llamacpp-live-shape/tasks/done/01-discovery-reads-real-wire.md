# Discovery reads the real llama.cpp wire

## Parent

PRD: `.agents.local/work/2026-12-25_llamacpp-live-shape/PRD.md`

## Type

AFK

## Phase

1 (Discovery reads the real wire)

## What to build

Llama.cpp discovery reads what the server actually reports, from a single
source (`<native-root>/props`), and stores honest metadata in the provider
snapshot. The `/props` reading is a pure function of the response body:

- Context length comes from `default_generation_settings.n_ctx` only — the
  nested location the live wire actually uses. The previously implemented
  top-level `n_ctx` read was an unverified guess and must not be read
  (guards the original bug's guess from creeping back). A readable `/props`
  without `n_ctx` degrades to 0 (unknown), the pre-existing graceful path.
- `chat_template_caps.supports_tools` → snapshot `Tools`;
  `chat_template_caps.supports_reasoning_effort` → snapshot `Thinking`
  (true whenever the flag is true, levels or not);
  `chat_template_caps.reasoning_effort_levels` → snapshot `ReasoningLevels`,
  each entry parsed through the existing thinking-level parser with unknown
  names dropped; `reasoning_effort_rejected` is ignored (redundant).
  `modalities.vision` → snapshot `Vision`.
- The `/v1/models` `capabilities` array is ignored — `/props` is the single
  source of capabilities.
- Hard-fail posture: if `/props` is unreachable, non-2xx, malformed JSON, or
  lacks `chat_template_caps`, discovery fails with a descriptive error naming
  the endpoint and telling the user to upgrade llama.cpp server (the same
  posture as ollama's missing-capabilities error). Snapshot capability fields
  stay plain booleans; no tri-state unknown.

The provider snapshot (`db.ProviderModel`) gains `ReasoningLevels []string`
alongside `Tools`/`Thinking`/`Vision`/`ContextLength`; it is a JSON blob, so
old snapshots decode with the field absent. No SQL migration.

The fake llama.cpp test upstreams are reshaped to the captured live wire shape
(the `data` array with `id` entries and a full `/props` document including
`default_generation_settings`, `chat_template_caps`, and `modalities`),
replacing the fabricated `{"n_ctx":4096}` / `{"data":[{"id":"qwen2.gguf"}]}`
fixtures — tests encode evidence, not guesses.

Wire contract (captured live, 2026-12-25): `/props` has
`default_generation_settings: {params, n_ctx}` (n_ctx beside params, not
inside it), `chat_template_caps` with the booleans/arrays above, and
`modalities: {vision, video, audio}`.

## Acceptance criteria

- [ ] Pure `/props` reader unit-tested against the captured live JSON and negative shapes: nested `n_ctx` read; top-level `n_ctx` NOT read; missing `chat_template_caps` fails; caps without `n_ctx` degrades to 0; unknown reasoning-level names dropped; `reasoning_effort_rejected` ignored
- [ ] Fake llama.cpp test upstreams match the captured live wire shape (both `/v1/models` and `/props`)
- [ ] Happy path produces honest snapshot metadata (tools, thinking, reasoning levels, vision, context length) stored in the provider snapshot
- [ ] Unreachable, non-2xx, malformed, and caps-less `/props` each fail discovery with the upgrade-naming error
- [ ] Existing llama.cpp connection picks up honest metadata on the next discovery refresh (no re-add)
- [ ] Full build and Go test suite green

## Blocked by

None - can start immediately

## COMMENTS

- **What was done:** Replaced `probeLlamaCppContext` with a pure
  `parseLlamaCppProps` reader of the captured live wire shape: nested
  `default_generation_settings.n_ctx` only (top-level `n_ctx` not read,
  guarded by a regression test), `chat_template_caps` mapped to
  Tools/Thinking/ReasoningLevels (existing thinking-level parser, unknown
  names dropped, `reasoning_effort_rejected` ignored), `modalities.vision`
  to Vision. Hard-fail posture: unreachable/non-2xx/malformed/caps-less
  `/props` fail discovery with an endpoint-naming "upgrade llama.cpp
  server" error. Added `ReasoningLevels []string` to `db.ProviderModel`
  (JSON blob, no migration). Reshaped all fake llama.cpp test upstreams
  to the captured live wire shape and added happy-path honest-metadata,
  degradation, hard-fail, and refresh-without-re-add tests.
- **Assumptions:** The captured fixtures reconstruct the PRD-documented
  wire keys (the verbatim JSON was not attached to the task); values used
  are the reference server's (n_ctx 1048576, tools true, levels
  low/high/xhigh, no vision). The redundant `meta.n_ctx` on /v1/models is
  encoded as 999 (vs props' 1048576) so tests prove /props is the single
  source.
- **DEVIATIONS:**
  - The skill calls for a code-review subagent; no subagent-spawning tool
    was available in this run, so the stewart-code-review checklist was
    applied as a rigorous self-review pass instead (scope, correctness,
    tests-are-behavior, error-detail leakage checked; build/vet/tests run
    to verify rather than only reason).
  - `server/model_providers_test.go` needed an a priori adaptation
    (`!=` -> `reflect.DeepEqual`) because the new slice field makes
    `db.ProviderModel` non-comparable — a compile ripple of the schema
    change, in scope.
- **FOLLOW-UPS:**
  - Task 02 must flow snapshot `ReasoningLevels` into the llama.cpp
    adapter config, delete the hardcoded level set and the forced
    `medium` wire default.
  - Case-variant level names (e.g. "LOW") are dropped, matching the
    modelsources fail-closed precedent; revisit only with live evidence.
- **Test command + result:** `go test ./llm/llamacpp ./llm/ollama ./models ./modelsources ./modelproviders ./db ./llm` — all pass. Full `go test ./...` — only the five pre-existing environmental failures (claudetool TestIsNoTrailerSet, claudetool/browse TestScreencastStartStop, server PTY trio); no new failures.
