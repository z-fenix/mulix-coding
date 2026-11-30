# Promote a spike in build

Use this when a task reuses source from a throwaway prototype (spike).

Start from the delivery baseline without the
prototype implementation. Derive or review the mapped test against the
approved spec and observe its behavioral RED there. Only then apply the
prototype source needed for this task, run GREEN, and review the result.
A separately built, throwaway prototype is not production code written
ahead of its test: it can be reused *after* RED without rewriting it.
This promotion rule applies to both executors, ahead of generic TDD
cleanup guidance. When dispatching an implementer, pass the prototype
location and the RED-before-import rule alongside the task brief.
Keep the original prototype outside the delivery workspace; its logs,
pass claims and approvals do not count toward closure. If early reuse
already made the test pass, preserve the work and agree how to restore
the pre-prototype baseline safely. RED and GREEN must run in the same
delivery checkout and change. Stop if that baseline cannot be restored;
a passing test, an artificial failure, or a CHECK cannot substitute for RED.
