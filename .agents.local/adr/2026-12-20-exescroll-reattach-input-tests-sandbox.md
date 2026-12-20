# ADR: Accept two exe-scroll integration test failures in this sandbox

## Date

2026-12-20

## Status

Accepted. Supersedes nothing; will be superseded/removed when the filed
backlog task lands (see Resolution).

## Context

While establishing the green baseline for the llama.cpp provider task run, two
pre-existing Linux integration tests in `server/` fail deterministically (100%,
reproduced many times) in this environment:

- `TestExeScrollCloseOnExitPolicyPersists`
- `TestExeScrollSessionsShareExecutableMapping`

Both fail with `timed out waiting for terminal message kind 1` (terminalExit)
at `server/terminal_exescroll_integration_test.go:106` and `:236`. Everything
else in `./server`, `./exescroll`, `./pty`, and `./llm/...` is green. The
failures predate and are unrelated to the llama.cpp provider work.

A dedicated debugging pass (subagent, /proc evidence, targeted probes)
established the root cause:

1. The exe-scroll session server daemonizes: it double-forks and is reparented
   to PID 1. Its `sh -c` wrapper and the `bash --login -c` running the session
   command are its children.
2. In this sandbox the session server's SIGUSR2 disposition is NOT
   default-terminate (a plain Go child of the test process also survives
   SIGUSR2), so `exeScrollPTYClient.Close()`'s SIGUSR2 tears nothing down.
   Even SIGKILL to the session server leaves the wrapper and `read`-bash alive
   and orphaned, and the exit-status file is never written.
3. The tests' flow — spawn a persistent session running `read -r _`, close the
   first client, reattach, send `\n`, expect terminalExit — depends on input
   delivered through the reattached socket client reaching the session's
   command. That delivery path does not work here: input via the original PTY
   client DOES reach the command and produce the exit file (probe passes), but
   input via a reattached client after detach never lands; the read-bash stays
   in state S forever and both tests time out at exactly 10s.
4. It is not parallelism, not the pinned exe-scroll binary (re-fetched; digest
   matches), and not fixable in server source without changing intentional
   production semantics (persistent sessions survive client detach).

The semantics these tests exercise work in the environment where they were
authored; they are broken-by-design *in this sandbox*, not a product bug.

## Decision

Accept these two test failures in this environment for the duration of the
llama.cpp provider task run. Task verification treats the rest of the suite
(`go test ./server ./llm/...` minus the two named tests) as the green
baseline. The tests are left unmodified — not skipped, not weakened — so their
assertions keep running wherever the semantics hold.

## Resolution

This will be resolved by the filed backlog task
`.agents.local/work/2026-12-10_llama-cpp-provider/tasks/follow-ups/exescroll-reattach-input-compat-guard.md`
(HITL): write an environment-compatibility probe that skips the two tests only
where the detach/reattach input-delivery semantics are unavailable. Once that
task is complete, remove this ADR.
