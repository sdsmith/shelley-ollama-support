# Decide whether the dialog should permit editing an existing cloud connection with a blank key

## Parent

Noted during task 01 (01-connect-ollama-cloud.md), 2026-12-05.

## Type

FOLLOW-UP — needs user review; nothing executes it until the user converts it.

## What to build

The server accepts a blank key on update for a cloud connection (blank input keeps the saved key, so no blank-key state can result), but the Connect dialog currently requires a typed non-blank key whenever the Ollama Cloud endpoint is selected — including when editing/renaming an existing cloud connection. Renaming an existing cloud connection therefore requires re-entering the key even though the server would keep the saved one. This follows the task text literally; decide whether the dialog should loosen this for the edit state (a PRD/product decision, not code yet).

## Acceptance criteria

- [ ] Reviewed by the user and converted into a real task (or rejected) — this file is a parking place, not a plan
