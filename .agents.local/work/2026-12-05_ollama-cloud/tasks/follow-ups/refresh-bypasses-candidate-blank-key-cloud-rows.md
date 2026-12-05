# Refresh bypasses candidate(): pre-change blank-key cloud rows would still refresh

## Parent

Noted during task 01 (01-connect-ollama-cloud.md), 2026-12-05.

## Type

FOLLOW-UP — needs user review; nothing executes it until the user converts it.

## What to build

Refresh bypasses `candidate()` (per task 01's explicit Check/Create/Update scope). A cloud `ollama` row created before the change (when keys were optional) with a blank key would therefore still refresh successfully. If hardening is wanted, make Refresh reject or re-validate cloud connections with a blank key. Current behavior is consistent with the documented scope; this is a note for whether that scope should widen.

## Acceptance criteria

- [ ] Reviewed by the user and converted into a real task (or rejected) — this file is a parking place, not a plan
