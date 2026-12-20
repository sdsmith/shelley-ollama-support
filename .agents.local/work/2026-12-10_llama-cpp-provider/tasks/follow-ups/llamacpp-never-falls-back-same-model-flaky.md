# Re-add TestLlamaCppNeverFallsBackToSameModel once the sandbox flip is root-caused

## Parent

Noted during task 03 (03-workhorse-pin.md), 2026-12-20. See the COMMENTS in
tasks/done/03-workhorse-pin.md and the ADR
.agents.local/adr/2026-12-20-exescroll-reattach-input-tests-sandbox.md for
the environment-incompatibility class this belongs to.

## Type

FOLLOW-UP — needs user review; nothing executes it until the user converts it.

## What to build

Task 03 planned a mirror of `TestOllamaCloudNeverFallsBackToSameModel` for the
llama.cpp provider (`TestLlamaCppNeverFallsBackToSameModel`, strict-selection
assertion: a llama.cpp conversation never falls back to another provider's
model). In the sandbox environment the strict-selection assertion flips
deterministically for reasons unrelated to the production code: with an
otherwise byte-identical test file, adding a single `t.Logf` line makes it pass
and removing it makes it fail, while the equivalent ollama test passes either
way. Direct instrumentation of `findWorkhorseModelIDMatching` proved the
production pin branch returns the conversation model correctly, so the pin
itself is proven by the three shipped tests. The dropped test's body is
trivial.

Root-cause the sandbox test-environment condition that flips the assertion,
then re-add the test.

## Acceptance criteria

- [ ] Root cause identified for the sandbox-flipped strict-selection assertion
- [ ] `TestLlamaCppNeverFallsBackToSameModel` re-added and passing (or the
      follow-up rejected with a reason)
