# Promote a spike in build

Use this when a task reuses source from a throwaway prototype (spike).

Start from the delivery baseline without the prototype implementation. Write or
review the task's test against the approved spec and watch it fail there. Only
then apply the prototype source this task needs, watch the test pass, and review
the result: a separately built prototype is not production code written ahead of
its test, so it can be reused after that failure without rewriting it.

This rule applies to every executor, ahead of generic TDD cleanup guidance. When
dispatching an implementer, pass the prototype's location and this rule with the
task brief. Keep the original prototype outside the delivery workspace; its logs,
pass claims and approvals do not count.

If early reuse already made the test pass, preserve the work and agree with the
human how to restore the baseline without the prototype. Stop if it cannot be
restored: a passing test or an artificial failure does not show that the test
detects the missing behavior.
