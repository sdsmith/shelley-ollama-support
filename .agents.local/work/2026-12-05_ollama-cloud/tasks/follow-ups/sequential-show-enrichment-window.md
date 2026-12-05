# Sequential /api/show enrichment within the shared discovery window

## Parent

Noted during task 02 (02-discovery-context-enrichment.md), 2026-12-05.

## Type

FOLLOW-UP — needs user review; nothing executes it until the user converts it.

## What to build

Enrichment issues one `POST /api/show` per model lacking `details.context_length`, sequentially, inside the shared 30s discovery window. Correct per the one-POST-per-model spec and trivial today (27 cloud models, all fast). If model counts grow or the window feels tight, consider parallelizing or budgeting per-request time. No action wanted now — a note for when scale changes.

## Acceptance criteria

- [ ] Reviewed by the user and converted into a real task (or rejected) — this file is a parking place, not a plan
