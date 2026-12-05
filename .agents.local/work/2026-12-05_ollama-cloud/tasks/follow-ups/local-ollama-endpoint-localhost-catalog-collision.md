# Follow-up — local Ollama endpoint / localhost-catalog collision

## Source
Task 04 (route output limits), code review boundary note:
`review/review-task-04/review.md`.

## Context

Task 04 keys the cloud output-limit lift on catalog exactness alone
(`modelsdev.LookupProviderModel` resolving the model), relying on the PRD's
"in practice only cloud endpoints resolve" premise. The embedded
`api.json` also carries localhost-hosted catalog entries:

- `privatemode-ai` at `http://localhost:8080/v1` (lists `glm-5.3-flash`,
  `glm-5.3`, `gpt-oss-120b`, `kimi-k2.6`, ...)
- `lmstudio` at `http://127.0.0.1:1234/v1`
- `atomic-chat` at `http://127.0.0.1:1337/v1`
- `lynkr` at `http://127.0.0.1:8081/v1`

A stored **local** `ollama` provider connection whose endpoint host (and
port-path tie-break) matches one of these entries and whose model id
collides with the entry's catalog ids would resolve exactly — and since
task 04, lift the route's output limit above 32768 on that local route.
No today-reachable configuration collides (Ollama presets are 11434 and
`host.docker.internal`), and an exact collision requires port-level
agreement with one of the four catalog proxy hosts, so this is a premise
risk about future `api.json` refreshes, not a live bug.

## Options when revisiting

- Verify the premise after each `api.json` refresh (which localhost-catalog
  ids could collide with typical Ollama ids on which hosts).
- Or give `providerEntry`'s ollama case an explicit cloud gate (duplication
  of `modelproviders.isOllamaCloudEndpoint` — weighs against the
  one-mechanism rule; revisit only if a real collision appears).
