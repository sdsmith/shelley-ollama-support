# PRD: llama.cpp live-shape fixes — honest capabilities and context length

## Problem Statement

A user added their llama.cpp `llama-server` as a provider connection and the
model appeared, chat worked, but the model picker lied about the model in two
ways:

- **No context length.** The picker shows no context length for the llama.cpp
  model while the ollama provider on the same host correctly shows one.
  Discovery reads the context length from the wrong place in llama.cpp's
  `/props` response, so it always degrades to "unknown" even though the value
  is on the wire.
- **False "no tools" badge and invisible reasoning levels.** The picker shows
  a "no tools" badge on a server that reports `supports_tools: true`, and the
  reasoning-effort section is hidden on a server that offers `low` / `high` /
  `xhigh`. The previous implementation deliberately left capabilities
  "unknown" because discovery was assumed unable to see them; that assumption
  is empirically false, so the posture ships known-wrong metadata.

The user sees a picker that misrepresents what their server actually does.

## Solution

Discovery reads what the llama.cpp server actually reports, from a single
source (`/props`), and flows it through the existing capability machinery:

- The context length is read from where the live wire actually puts it
  (`default_generation_settings.n_ctx`), so the picker shows the real value.
- Tools, thinking, and vision are parsed from `/props` `chat_template_caps`
  and `modalities` and stored in the provider snapshot, so the picker's
  badges and reasoning-effort levels reflect the server's own report.
- The reasoning-effort level list the server advertises flows into the
  existing reasoning-level machinery (picker options, `/model` command),
  replacing the adapter's hardcoded level set.
- If `/props` cannot be read — the server is not a llama.cpp server that
  reports its own metadata — discovery fails loudly with an error naming the
  endpoint and telling the user to upgrade, rather than silently listing
  models with invented metadata.

No UI component changes are expected: the picker already renders
`supports_tools`, `supports_reasoning`, `reasoning_levels`, and context
length. The fix is entirely in what discovery reports. A live UI walk
verifies the result.

## User Stories

1. As a user with a llama.cpp server, I want the model picker to show the
   server's real context length so that I choose a model knowing its window.
2. As a user with a llama.cpp server that supports tools, I want the picker
   to stop showing a false "no tools" badge so that I trust what it says.
3. As a user with a llama.cpp server that supports reasoning effort, I want
   the reasoning-effort picker to appear with the levels the server actually
   accepts (`low`, `high`, `xhigh` on the reference server) so that I can use
   a capability I have.
4. As a user, I want the reasoning levels offered for a llama.cpp model to be
   exactly the ones its server accepts, so that selecting a level never
   produces a request the server rejects.
5. As a user, I want a llama.cpp conversation with no reasoning level chosen
   to think at the model's own default, so that Shelley does not force a
   level the server rejects (the reference server rejects `medium`).
6. As a user, I want "off" to remain selectable for a llama.cpp model whose
   server does not list an effort vocabulary, so that I can always turn
   thinking off.
7. As a user, I want vision to be detected from the server's reported
   modalities so that image-capable llama.cpp models are usable without me
   editing anything.
8. As a user, I want discovery to fail with a clear error when the endpoint
   does not report its own metadata, so that I learn the connection is broken
   at add/refresh time instead of chatting against invented metadata.
9. As a user, I want the discovery error to name my endpoint and say to
   upgrade llama.cpp server, so that I know exactly what to fix.
10. As a user, I want context length to still show as unknown (rather than
    failing discovery) when `/props` is readable but reports no `n_ctx`, so
    that a minor metadata gap does not block a working connection.
11. As a user, I want my existing llama.cpp connection to pick up the honest
    metadata on the next discovery refresh, so that I do not have to re-add
    the connection.
12. As a user, I want a llama.cpp model with no reasoning support reported by
    its server to keep the reasoning section hidden, so that the picker does
    not offer a capability the server lacks.
13. As a user, I want the `/model` slash command to accept exactly the
    reasoning levels a llama.cpp server advertises, so that the command
    surface matches the picker.
14. As a developer, I want the `/props` reading logic to be a pure function
    of the response body so that it can be tested against captured wire data
    without a network or a fake server.
15. As a developer, I want the fake llama.cpp test upstreams to match the
    captured live wire shape, so that tests encode evidence rather than
    guesses.
16. As a developer, I want `/props` to be the single source of llama.cpp
    capabilities so that discovery cannot disagree with itself about what a
    model supports.
17. As a developer, I want the hardcoded llama.cpp reasoning level set gone,
    replaced by the snapshot's levels, so that there is exactly one place
    level vocabulary comes from.
18. As a developer, I want the adapter to stop forcing a `medium` wire
    default, so that "no level chosen" means "server's default" rather than
    "a level the server may reject".

## Implementation Decisions

All decisions below were made in a grill session against a live capture of
the user's llama.cpp server (2026-12-25). The wire contract below is the
empirical evidence; the previous PRD's decision 5 (capabilities "stay unknown
and surface as request-time errors") is retired for llama.cpp because its
premise — discovery cannot see capabilities — is false.

### Wire contract (captured live, 2026-12-25)

`GET <endpoint>/v1/models` returns an object with keys `models`, `object`,
`data`. Shelley reads the standard **`data` array**; its entries have keys
`id`, `aliases`, `tags`, `object`, `architecture`, `created`, `owned_by`,
`meta`, where `id` is the GGUF path and serves as the route identifier
(existing parser, unchanged — the response also carries a non-standard
`models` mirror keyed by `name`/`model` with no `id`; it is ignored, as is
the redundant `meta.n_ctx`).

`GET <native-root>/props` (the stored endpoint minus `/v1`) returns an object
including:

- `default_generation_settings`: `{params, n_ctx}` — `n_ctx` sits **beside**
  `params`, not inside it. This is the only location read.
- `chat_template_caps`: booleans `supports_tools`, `supports_tool_calls`,
  `supports_parallel_tool_calls`, `supports_object_arguments`,
  `supports_system_role`, `supports_typed_content`, `supports_preserve_reasoning`,
  `supports_string_content`, `supports_reasoning_effort`; arrays
  `reasoning_effort_levels` (e.g. `["low","high","xhigh"]`) and
  `reasoning_effort_rejected` (e.g. `["minimal","medium","max"]`).
- `modalities`: `{vision, video, audio}` booleans.

### Decisions

1. **`/props` is the single source of capabilities.** The `/v1/models`
   `capabilities` array is ignored: on the reference server it says only
   `["completion"]`, adding nothing `/props` does not say better, and
   admission of listed llama.cpp models is already unconditional. One probe,
   one source of truth. If a future llama.cpp build enriches the array, that
   shape change is met with evidence, not speculation.
2. **Context length is read from `default_generation_settings.n_ctx` only.**
   The previously implemented top-level `n_ctx` read was an unverified guess
   (no ollama lineage — ollama's wire uses `details.context_length` /
   `model_info`, never `n_ctx`); its test fixture was fabricated. No
   accept-both. A missing `n_ctx` inside a readable `/props` degrades to 0
   (unknown context length) — the pre-existing graceful path, which is honest
   because the value is genuinely absent.
3. **Capability mapping** from `chat_template_caps` and `modalities`:
   - `supports_tools` → snapshot `Tools`
   - `supports_reasoning_effort` → snapshot `Thinking`;
     `reasoning_effort_levels` → snapshot `ReasoningLevels`, each entry parsed
     through the existing thinking-level parser with unknown names dropped.
     `reasoning_effort_rejected` is ignored (redundant given the explicit
     list).
   - `modalities.vision` → snapshot `Vision`
   - `Thinking: true` whenever `supports_reasoning_effort: true`, **levels or
     not**: the level list is UI vocabulary, not an input gate. With no level
     chosen and no forced service default, no `reasoning_effort` field goes on
     the wire and the model thinks at its server-side default.
4. **Hard-fail when capabilities cannot be read.** The llama.cpp provider type
   is defined by a server that reports its own metadata, so `/props` is
   expected: if it is unreachable, returns a non-2xx status, is malformed
   JSON, or lacks `chat_template_caps`, discovery fails with a descriptive
   error naming the endpoint and telling the user to upgrade llama.cpp
   server — the same posture as ollama's missing-capabilities error. When
   discovery succeeds, `Tools`/`Thinking`/`Vision` are always observed, so
   the tools badge is never false-by-ignorance. Consequently the provider
   snapshot's capability fields stay plain booleans; no tri-state
   unknown representation is introduced.
5. **Provider snapshot schema** gains `ReasoningLevels []string` alongside
   the existing `Tools`/`Thinking`/`Vision`/`ContextLength` fields. The
   snapshot is a JSON blob; old snapshots decode with the field absent, which
   is correct (that discovery observed nothing). No SQL migration.
6. **Adapter changes** (`llm/llamacpp`): the config gains a
   `ReasoningLevels []ThinkingLevel` field sourced from the snapshot; the
   hardcoded off…max level set is deleted; `ThinkingLevelOff` is always
   prepended to the snapshot levels (off is the absence of reasoning, always
   available; the server's list never names it — that is expected, not a
   rejection); the service-level forced `medium` wire default is removed so
   an unset conversation level sends no `reasoning_effort` at all. When the
   snapshot claims no thinking, reasoning stays disabled as today.
7. **Route construction** (`models` provider routes): the snapshot's
   reasoning levels are passed into the llama.cpp adapter config. The tools
   passthrough and context-length clamping already work and are unchanged.
   The deliberate asymmetry — llama.cpp does not get the catalog-exact
   output-limit lift that ollama gets — is kept.
8. **Default reasoning level** stays empty on the wire (the server reports no
   default effort; "empty means the provider picks its own default" is the
   existing contract). The UI shows its "defer to the model" sentinel in that
   case.
9. **UI**: no component changes. The picker already renders
   `supports_tools` (pointer, absent when unknown), `supports_reasoning`,
   `reasoning_levels`, and `max_context_tokens`. For the phantom state
   "thinking claimed but no levels advertised" (a self-contradictory wire
   shape), the existing fallback — offer the conventional list minus `max` —
   is kept; no new UI state is built for it. Revisit with evidence if it ever
   appears live. Per the project rule that tool-capability changes and their
   UI rendering ship together, this PRD's UI obligation is the live walk, not
   an edit.
10. **Ollama paths are untouched.** Ollama discovery keeps reading its own
    wire (`/api/tags` capabilities, `/api/show` enrichment) and its adapter
    keeps its hardcoded level set (its wire reports only thinking
    yes/no). The two provider types now differ honestly: llama.cpp's levels
    come from the server, ollama's from convention.

### Architectural Decision Records

No ADRs were created in this session: every decision above is a discovery/
adapter behavior change that is cheap to reverse and fully recorded here.
The one prior ADR in the repo (exe-scroll reattach input tests) is unrelated.

## Testing Decisions

Good tests here verify **external behavior**: the bytes on the wire in, the
metadata out, the errors named — never the internal struct shapes.

- **`/props` reader (pure function)**: unit-tested against the captured live
  JSON and its negative shapes — nested `n_ctx` read; a top-level `n_ctx`
  must NOT be read (guards the original bug's guess from creeping back);
  missing `chat_template_caps` fails; caps without `n_ctx` degrades to 0;
  unknown reasoning-level names dropped; `reasoning_effort_rejected` ignored.
  Prior art: the existing discovery parser tests.
- **Discovery (fake upstream)**: the fake llama.cpp test upstreams are
  reshaped to the captured live wire shape (both the `data` array with `id`
  and the `/props` document), replacing the fabricated
  `{"n_ctx":4096}` / `{"data":[{"id":"qwen2.gguf"}]}` fixtures. Cases: happy
  path produces honest snapshot metadata; unreachable `/props`, non-2xx
  `/props`, malformed `/props`, and caps-less `/props` each fail discovery
  with the upgrade-naming error. Prior art: the existing ollama and llama.cpp
  discovery/manager tests.
- **Adapter**: levels come from config; `off` is prepended; no `medium`
  default is sent when no level is chosen; `reasoning_effort` is sent only
  for a chosen level. Prior art: the existing llama.cpp adapter tests.
- **Provider route**: snapshot metadata (tools, thinking, levels, context
  length) surfaces in the model list entry. Prior art: the ollama model-list
  tests.
- **Live walk (manual, phase 3)**: against the real server — connection
  refresh shows honest metadata; picker shows context length, no tools badge
  (tools supported), reasoning levels low/high/xhigh plus off; chat
  round-trips at each advertised level; with no level chosen the request
  carries no `reasoning_effort`. This completes the unfinished live-e2e UI
  walk from the previous PRD's task 04.

All automated tests are hermetic (fake upstreams); none depend on the tailnet
server being up, though it was reachable during planning and can be used for
the manual walk.

## Phases

1. **Discovery reads the real wire.** Extract the pure `/props` reader; wire
   it into llama.cpp discovery with the hard-fail posture; add
   `ReasoningLevels` to the provider snapshot; reshape the fake test
   upstreams to the captured live wire shape; land the parser and discovery
   tests. After this phase, discovery stores honest metadata.
2. **Route and adapter consume it.** Flow snapshot levels into the llama.cpp
   adapter config; delete the hardcoded level set and the forced `medium`
   default; land adapter and provider-route tests. After this phase the
   picker shows the real badges, levels, and context length.
3. **Live e2e + UI walk.** Manual verification against the live llama.cpp
   server: refresh the connection, check picker metadata, chat at each
   advertised reasoning level, confirm no `reasoning_effort` on the wire when
   no level is chosen. Completes the previous task-04 UI walk.

## Out of Scope

- Per-capability selection UI for provider-connection routes (parked
  follow-up from the previous PRD; would benefit ollama too).
- Parsing or honoring the `/v1/models` `capabilities` array.
- The catalog-exact output-limit lift for llama.cpp (the existing asymmetry
  is deliberate and kept).
- Any change to ollama discovery or the ollama adapter.
- The two unrelated parked follow-ups from the previous PRD (sandbox
  test-compat guard; flaky mirror test).

## Further Notes

- The reference server (`http://evo.tail5997b8.ts.net:19000/v1`, one GGUF
  model, no API key, `n_ctx` 1048576, tools supported, reasoning levels
  low/high/xhigh with minimal/medium/max rejected, no vision) is the empirical
  basis for every wire-shape decision; it was reachable during planning but
  may not stay up. Tests must not depend on it.
- The handoff that motivated this PRD is
  `HANDOFF.md` in this folder; the grill-session scratch notes that produced
  the decisions have been folded into this document and can be discarded once
  the PRD is accepted.
- Rebuilding: Go changes only (no UI or migration edits), but per project
  convention run the full build and Go test suite before landing; the UI
  bundle must exist for tests that embed it.
