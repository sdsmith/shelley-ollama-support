# Distinguish error wording for /api/show failures

## Parent

Noted during task 02 (02-discovery-context-enrichment.md), 2026-12-05.

## Type

FOLLOW-UP — needs user review; nothing executes it until the user converts it.

## What to build

Show-failure errors currently use one message for all causes (transport error, non-2xx status, malformed `model_info`), matching the strict missing-capabilities precedent. If operators want to distinguish cause, split the wording into transport vs HTTP-status vs parse cases. Purely cosmetic diagnostics; behavior is already correct (502 naming endpoint + model, never echoing the upstream body).

## Acceptance criteria

- [ ] Reviewed by the user and converted into a real task (or rejected) — this file is a parking place, not a plan
