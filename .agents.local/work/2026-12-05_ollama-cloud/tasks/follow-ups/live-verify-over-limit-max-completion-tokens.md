# Live-verify: does ollama.com clamp or reject an over-limit max_completion_tokens?

## Parent

Noted during task 04 (04-cloud-route-output-limits.md), 2026-12-05.

## Type

FOLLOW-UP — needs user review; nothing executes it until the user converts it.

## What to build

For a catalog-matched cloud model (e.g. `kimi-k3`, catalog output 1048576), route mapping now sends `max_completion_tokens` = the catalog value. Whether ollama.com clamps or rejects a value over a model's real output limit is the PRD's recorded open verification item — it needs a real `OLLAMA_API_KEY` and is part of the manual live-verification checklist (observe clamp vs reject; if rejected, tighten the catalog-consultation rule). Task 01–04 could not run it (no live account in the implementing environment).

## Acceptance criteria

- [ ] Reviewed by the user and converted into a real task (or rejected) — this file is a parking place, not a plan
