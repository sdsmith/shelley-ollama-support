# Probe verdict posture: retry ladder, 429 handling, and verdict wording

## Parent

Noted during the final review of the 2026-12-05 Ollama Cloud work, 2026-12-05.

## Type

FOLLOW-UP — needs user review; nothing executes it until the user converts it.

## What to build

The Check probe inherits the adapter's retry ladder for transport/5xx/429 failures, bounded only by the probe's own ~30s context — a flaky or slow upstream keeps Check hanging before the generic failure verdict. Related: a valid-but-rate-limited key (429) ends in the generic "failed the API key probe" message, so a key verdict cannot be distinguished from rate limiting (conservative, fail-closed, but the message misleads). If hardening is wanted: skip or shorten the retry ladder for the probe, treat 429 as a distinct verdict (e.g. rate-limited at ollama.com), and keep the body never echoed. Deliberately not fixed in the initial run to avoid changing the probe's trust posture without review.

## Acceptance criteria

- [ ] Reviewed by the user and converted into a real task (or rejected) — this file is a parking place, not a plan
