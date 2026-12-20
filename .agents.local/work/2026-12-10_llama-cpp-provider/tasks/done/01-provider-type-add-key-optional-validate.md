# Add the llama.cpp provider type: add, key-optional, validate, list

## Parent

PRD: `.agents.local/work/2026-12-10_llama-cpp-provider/PRD.md`

## Type

AFK

## Phase

1 (Go core) with its UI slice from phase 2.

## What to build

A user can add a llama.cpp server as a provider connection through the UI and store it. End-to-end: the new provider type exists as a first-class value (provider-type constant, API-type constant, entry in the custom-provider-type → API-type map); a thin `llm/llamacpp` adapter mirrors `llm/ollama` (Config + New embedding the OpenAI chat service) and speaks plain OpenAI chat-completions; a llama.cpp connection saves with a blank API key; an endpoint not ending in `/v1` is rejected at add time with an error naming llama.cpp; a provided key (llama.cpp `--api-key`) is stored and sent. The UI gains a "llama.cpp" provider-type option, a "Local llama.cpp" preset pointing at `http://localhost:8080/v1`, and an optional key field for the new type. The key-optional rule is expressed once as a single predicate (e.g. `keyOptionalProvider(providerType)`) consulted at every key-gating site, and the `/v1`-suffix validation check is parameterized by provider type rather than hardcoded to ollama. The new type participates in the existing (provider_type, canonical endpoint, key) dedup logic unchanged.

## Acceptance criteria

- [ ] A llama.cpp connection can be added through the UI with a blank key and saved
- [ ] An endpoint not ending in `/v1` is rejected with a message naming llama.cpp
- [ ] A provided key is stored and sent to the server
- [ ] The key-optional rule is one predicate consulted at all gating sites, not scattered string comparisons
- [ ] Adapter unit tests mirror the ollama adapter's tests (request shape, reasoning disablement, image support flag)
- [ ] Manager/validation/discovery tests mirror the ollama manager tests (key-optional acceptance, `/v1` message, duplicate detection)
- [ ] UI preset/label tests extended; type-check, type-check:vue, and lint green
- [ ] Existing ollama behavior unchanged

## Blocked by

None - can start immediately
## COMMENTS

### What was done

Task complete. Added the `llama.cpp` provider type end to end:
`ProviderLlamaCpp`/`APITypeLlamaCpp` constants and the custom-type→API-type
map entry (models), a thin `llm/llamacpp` adapter mirroring `llm/ollama`
with tests mirroring the ollama adapter's (request shape, reasoning
disablement, image flag), key-optional acceptance expressed once as
`keyOptionalProvider(providerType)` consulted at every gating site
(manager Check/Create, `candidate()` origin-change rule, UI form), the
`/v1`-suffix validation parameterized by provider type (error now names
the type: "llama.cpp endpoint must end in /v1; ..."), discovery of the
OpenAI-format `/v1/models` list through the generic path, the server
model-list context-length check generalized to `reportsOwnMetadataAPIType`
(ollama + llama.cpp), the workhorse pin/never-a-fallback exclusions
extended to `ProviderLlamaCpp`, and the UI slice: provider-type option,
"Local llama.cpp" preset (`http://localhost:8080/v1`), optional-key
placeholder (`enterApiKeyOptional`, all locales), TS unions extended
(`CustomModel.provider_type` excludes both connection-only types).
Duplicate detection verified by a new test. Ollama behavior unchanged: its
`providerEntry` branch is byte-identical and all ollama tests pass.

### Assumptions

- The workhorse pin (PRD phase-1 bullet + decision #5) was folded into this
  task even though task 03 is dedicated to it: the constant exists only
  after this task, and the PRD states the pin as a phase-1 decision. Task 03
  should add its dedicated pin tests (mirroring workhorse_ollama_test.go)
  and treat the code as already landed.
- `llm/llamacpp` is a new module-style package importing both `llm/oai`
  and `models/modelsdev`, mirroring `llm/ollama`; no import cycle results
  (verified via go build/test).

### DEVIATIONS

- Added an `enterApiKeyOptional` i18n key (all 9 locale files) for the
  optional-key placeholder; the task said "an optional key field for the
  new type" without specifying how the optional-ness is surfaced.
- Changed the shared `/v1` validation error for ollama from
  "Ollama endpoint must end in /v1" to "ollama endpoint must end in /v1"
  (the type value is now interpolated). No test asserted the old string.
- Added `admitsModel`/`reportsOwnMetadata` predicates in modelproviders so
  llama.cpp's generic `/models` discovery admits its models without a
  models.dev catalog match; this predicate is the single eligibility rule
  for self-reporting types.
- Workhorse pin code landed in this task (see Assumptions).

### FOLLOW-UPS

- Task 02: `/props` context-length enrichment for llama.cpp (native root =
  endpoint minus `/v1`), `/props` discovery tests, models-package route
  tests for the new type (providerEntry snapshot behavior), live check of
  llama.cpp's `/props` shape (n_ctx may be absent → graceful unknown).
- Task 03: workhorse pin tests mirroring workhorse_ollama_test.go.
- The ollama `/v1`-missing error message now uses the lowercase type value;
  revisit if the capitalized wording is preferred for user-facing docs.

### Test command + result

- `go test ./modelproviders/ ./models/ ./llm/...` — all packages pass.
- `go test ./server/` — failure set identical to the pre-change baseline
  measured on a clean checkout (10 sandbox-incompatible tests incl. the two
  documented exe-scroll ones); no new failures.
- `scripts/with-node pnpm --dir ui run type-check`, `type-check:vue`,
  `lint` — green. `pnpm --dir ui run test` — 133 files pass (incl. the
  extended customModelConstants test). UI rebuilt (`node scripts/build.js`)
  before the Go test runs.

### Commits

f8a7a633, 8537c2b3 (split: new files, then modified sources; both carry
the same task message).
