# Run the new Ollama Cloud e2e test in a browser-equipped environment

## Parent

Noted during task 01 (01-connect-ollama-cloud.md), 2026-12-05; extended by task 03.

## Type

FOLLOW-UP — needs user review; nothing executes it until the user converts it.

## What to build

`TestE2EModelProvidersOllamaCloudKeyRequired` was written for the Cloud-key-gating flow (Ollama tab shows three presets; blank key disables Check/Connect; key enables them) but could not execute in the implementing environment: no Chrome/Chromium on PATH and no `ANTHROPIC_API_KEY` for script healing. It self-skips without `LAZYCUE_INTEGRATION=1`. Run it once in a browser-equipped environment (`LAZYCUE_INTEGRATION=1 make test-e2e`) so its cached script is written and the flow is actually exercised. A Check-probe-failure dialog e2e (bad key on a cloud connection shows the unauthorized error; task 03) would ride the same script with minimal extra steps.

## Acceptance criteria

- [ ] Reviewed by the user and converted into a real task (or rejected) — this file is a parking place, not a plan
