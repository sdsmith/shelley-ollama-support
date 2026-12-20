# Guard the two exe-scroll reattach-input tests on environment compatibility

## Parent

Noted during the llama.cpp provider task run (baseline established
2026-12-20). See the ADR `.agents.local/adr/2026-12-20-exescroll-reattach-input-tests-sandbox.md`
for the full findings. Once this task is complete, remove that ADR.

## Type

HITL — needs the user's sign-off on the guard condition (and ideally a run in
the environment where these tests were authored, to confirm the probe does not
skip them there).

## What to build

`TestExeScrollCloseOnExitPolicyPersists` and
`TestExeScrollSessionsShareExecutableMapping` (server/terminal_exescroll_integration_test.go)
fail deterministically in the sandbox environment used for the llama.cpp task
run, because they depend on exe-scroll's detach/reattach input-delivery
semantics that do not hold there. Write an environment-compatibility check
and skip these two tests only where the semantics are unavailable.

## Findings the task needs (from the debugging pass)

The two tests share this flow: spawn a persistent session running
`read -r _`, close the first client, reattach, send `\n`, expect terminalExit.
That flow requires that input sent through a *reattached* client still reaches
the session's command after the first client detached. In the broken
environment:

1. The exe-scroll session server daemonizes (double-forks, reparented to
   PID 1); its `sh -c` wrapper and `bash --login -c "read -r _"` are its
   children.
2. The session server's SIGUSR2 disposition is NOT default-terminate there (a
   plain Go child of the test process also survives SIGUSR2), so
   `exeScrollPTYClient.Close()`'s SIGUSR2 tears nothing down. Even SIGKILL to
   the session server leaves the wrapper and read-bash alive and orphaned; the
   exit-status file is never written.
3. Input via the *original PTY client* DOES reach the command and produce the
   exit file; input via a *reattached socket client* after first.Close() never
   lands — the read-bash stays in state S forever and both tests time out at
   exactly 10s.
4. Not parallelism, not the pinned exe-scroll binary (re-fetched; digest
   matches), not fixable in server source without changing intentional
   production semantics (persistent sessions survive client detach). The tests
   are broken-by-design *in this sandbox*, not a product bug.

## Suggested approach (not prescriptive)

A small probe (could be a `TestMain`-level check or a helper called by both
tests) that reproduces the tests' own flow once — spawn `read -r _`, close the
first client, reattach, send `\n` — and calls `t.Skip` with a clear reason only
if the terminalExit never arrives within a bounded window. Keep the guard
minimal and well-commented; do not weaken or delete any assertions in the two
tests; do not add sleeps. Verify the probe does NOT skip the tests in an
environment where the semantics work (run them there if available).

## Acceptance criteria

- [ ] The two tests skip cleanly (not fail) in the sandbox environment
- [ ] The two tests still run (and pass) in an environment where the
      detach/reattach input-delivery semantics work
- [ ] No assertions weakened, no sleeps added
- [ ] The ADR `.agents.local/adr/2026-12-20-exescroll-reattach-input-tests-sandbox.md`
      is removed once this task is complete
