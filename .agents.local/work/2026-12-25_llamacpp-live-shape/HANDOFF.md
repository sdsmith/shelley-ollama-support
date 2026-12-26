# Handoff: llama.cpp provider against the live server

Status of the predecessor work: the llama.cpp provider (tasks 01–04 under
`2026-12-10_llama-cpp-provider/`) is implemented, reviewed (approve), and
verified against the user's real server. Task 04 (live e2e) is complete except
for the UI walk. Two defects surfaced during live verification that the PRD
could not have anticipated, because its "open verification" section recorded
that the wire shape was never empirically confirmed. This handoff is the input
to planning that follow-up work.

## What was verified working (2026-12-25, against evo.tail5997b8.ts.net:19000)

- Connection save with a blank API key: 201, `model_count: 1`.
- Endpoint validation names llama.cpp when `/v1` is missing.
- Discovery listed the server's single model, `ready: true`, `api_type: llama.cpp`.
- A chat round-trip completed; the model replied correctly.

## Defect 1: context length is read from the wrong place

`probeLlamaCppContext` (`modelproviders/discovery.go`) unmarshals `/props` into
a struct with a top-level `n_ctx`. The live server does not put it there. It
puts it at `default_generation_settings.n_ctx` (= 500224 on this server). The
probe therefore finds nothing and degrades to 0, so the picker shows no context
length for the llama.cpp model while the ollama provider on the same host
correctly shows 262144.

The graceful-degradation path worked exactly as designed; the read path is
simply wrong for this server build. Decide whether to read the nested location,
accept both, or search for `n_ctx` anywhere in the document. Note the PRD's
acceptance criterion 5 and user story 12 both ask for honest context length in
the picker, so "stays unknown" is not a satisfying landing spot if the value is
present on the wire.

## Defect 2: capabilities are on the wire and we ignore them

The PRD decided tools/images/reasoning "stay unknown and surface as
request-time errors if wrong" (decision 5), on the assumption that discovery
could not see them. The live server disagrees:

- Each `/v1/models` entry carries `capabilities: ["completion"]` — an array,
  shaped exactly like the one the ollama native path already parses
  (`discoverOllama` reads `capabilities` for tools/thinking/vision).
- `/props` carries `chat_template_caps`, which is far richer than expected:
  `supports_tools`, `supports_parallel_tool_calls`, `supports_object_arguments`,
  `supports_reasoning_effort`, `reasoning_effort_levels: [low, high, xhigh]`,
  `reasoning_effort_rejected: [minimal, medium, max]`, plus `supports_system_role`
  and `supports_typed_content`.
- `/props` also carries `modalities: {vision, video, audio}`.

Consequence today: the picker shows a "no tools" badge on a server that reports
`supports_tools: true`. That badge is honest about what Shelley knows, but what
Shelley knows is wrong, and the user sees a lie. Reasoning levels are likewise
invisible, so `DefaultReasoningLevel` is empty and the model can offer `low` /
`high` / `xhigh` with nothing surfaced.

This is a scope question, not just a bug: honoring these fields means the
llama.cpp type starts populating capability metadata that no other OpenAI-shaped
type populates, and the grill session already parked "per-capability selection
UI for provider-connection routes" as a follow-up that would benefit ollama
too. Planning should decide whether to (a) parse what the wire offers now,
(b) keep the PRD's unknown-and-surface-errors posture and fix only the
misleading badge, or (c) park it.

## Observed wire shapes (verbatim, 2026-12-25)

`GET /v1/models` returns an object with keys `models`, `object`, `data`.
The `data` array's single entry has keys:

    name, model, modified_at, size, digest, type, description, tags,
    capabilities, parameters, details

with `capabilities: ["completion"]`, `parameters: ""`, `tags: [""]`,
`description: ""`, and `details` an object of empty strings (`parent_model`,
`format: "gguf"`, `family`, `families`, `parameter_size`,
`quantization_level`).

Note the entry has no `id` field — it has `name` and `model`. The generic
parser reads `id` and falls back to `name`; the live entry satisfies that only
by luck of the fallback. Worth confirming during planning which field is meant
to be the route's model identifier, and whether `model` (the full GGUF path)
or `name` is the stable one across server restarts.

`GET /props` returns an object with keys:

    default_generation_settings, total_slots, model_alias, model_ftype,
    model_path, modalities, media_marker, endpoint_slots, endpoint_props,
    endpoint_metrics, ui, ui_settings, chat_template, chat_template_caps,
    bos_token, eos_token, build_info, is_sleeping, cors_proxy_enabled

`default_generation_settings` has keys `params` and `n_ctx`; `n_ctx` sits
beside `params`, not inside it. `params` holds sampling defaults (temperature,
top_k, top_p, n_predict, …) and has no `n_ctx`.

## Constraints on the plan

- The live server is the only empirical evidence available; the user can bring
  it back up on request but disabled it during this session. Do not assume it
  stays up while planning.
- A fake llama.cpp test server shaped like the real one is the way to test
  without the network; the sandbox blocks the tailnet host unless the user
  approves network access, and an agent cannot grant that approval itself.
- `models/providers.go` `case "llama.cpp"` deliberately omits the
  catalog-exact output-limit lift that ollama gets; keep that asymmetry unless
  planning decides otherwise.
- Any change to tool/reasoning capability reporting touches the UI badge logic
  in `ModelPicker.vue` and the `supports_tools` / `supports_reasoning` fields
  on `ModelInfo`; per AGENTS.md rule 15, tool-capability changes and their UI
  rendering are updated together.
- The two follow-ups already parked under
  `2026-12-10_llama-cpp-provider/tasks/follow-ups/` are unrelated to these
  defects (a sandbox test-compat guard and a flaky mirror test); don't conflate.

## Suggested planning questions

1. Where should `n_ctx` be read from, and should the reader tolerate both the
   nested and top-level shapes across llama.cpp server versions?
2. Do we honor `capabilities` and `chat_template_caps` now, or keep the PRD's
   unknown posture and only stop emitting a badge we know to be wrong?
3. If we honor them, does the reasoning-effort level list flow into the
   existing `ReasoningLevels` / `DefaultReasoningLevel` machinery, or is that
   the parked per-capability-selection follow-up's job?
4. Which field is the route identifier — `name`, `model`, or an `id` that this
   server build simply omits?
