# Richer server-side logging for Check probe failures

## Parent

Noted during task 03 (03-check-api-key-probe.md), 2026-12-05.

## Type

FOLLOW-UP — needs user review; nothing executes it until the user converts it.

## What to build

Check's cloud probe failures surface only the 502 error to the dialog; upstream detail is deliberately discarded (no-upstream-detail precedent). If operators need diagnosis, add server-side slog logging of probe failures (status/cause, never the body) beyond the adapter's own warnings. Kept as-is to match discovery's logging posture.

## Acceptance criteria

- [ ] Reviewed by the user and converted into a real task (or rejected) — this file is a parking place, not a plan
