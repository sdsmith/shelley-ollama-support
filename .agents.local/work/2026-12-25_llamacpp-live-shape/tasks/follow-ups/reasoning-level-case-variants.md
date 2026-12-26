# Reasoning level case-variant names are dropped

## Parent

Noted during task 01 (01-discovery-reads-real-wire.md), 2026-12-25.

## Type

FOLLOW-UP — needs user review; nothing executes it until the user converts it.

## What to build

The /props reader parses `reasoning_effort_levels` entries through the existing
thinking-level parser, which is case-sensitive: a server advertising e.g. "LOW"
instead of "low" would have that level silently dropped. This matches the
modelsources fail-closed precedent, and no live server has been observed sending
case-variant names — revisit only with live evidence.

## Acceptance criteria

- [ ] Reviewed by the user and converted into a real task (or rejected) — this file is a parking place, not a plan
