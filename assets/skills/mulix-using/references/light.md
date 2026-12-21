# Light changes

A light change keeps four floors and drops the rest of the ceremony: a test
that really passes for every AC, one independent two-axis review, a full pass
before archive, and a human's merge. It has no spec confirmation, Issue, task
card, task receipt or ledger; `mulix state show` prints `light: true`. Each
section below replaces the same step of that phase's skill, and the skill
applies wherever this page is silent.

A change is light while all three **conditions** hold: its impact is bounded,
as `mulix-specify` defines it; one task delivers it; at most five ACs cover it.

## Specify

Fill `.mulix/templates/light-spec-template.md` (or `mulix preset resolve
light-spec-template`) at the pinned `spec_path`. It has four `##` sections and
no user stories: `- **AC-001** <observable result>`. Each AC states one result;
merging two to fit the limit hides a change that is not light.

- Under Assumptions, give the reason for each of the three conditions, every
  ruling, and the Issue the request came from, if any: the PR closes it.
- Ask only about product behavior the request, the code and the ADRs leave
  open, and wait for that answer. With nothing open, go on: the PR shows the
  ACs, and the human's merge confirms them.

Then `mulix state transition light-ready`, which leads straight to build. It
checks the spec's shape and the number of ACs, not the impact. A human may ask
for a higher class at any time.

## Build

Build it inline with `tdd`, one slice at a time, with the project's own test
commands instead of `mulix test run`: watch each new test fail for the missing
behavior, implement it, watch it pass. Rulings go under the spec's Assumptions.

An AC may become more precise or be joined by another while the conditions
hold; say so under Assumptions. Dropping or weakening one changes what the
request asked for: ask the human first.

Then [update the documents](../../mulix-build/SKILL.md#advance) this change made
wrong or incomplete; name them, or say why there are none, under Assumptions.

Done when every AC has a passing test that asserts it and every such document is
right, committed when commits are authorized. A blocked review is still one
batch for one fresh implementer, as
[review fix](../../mulix-build/references/review-fix.md) says, with the same test
commands and no receipts.

## Verify

1. Check the whole diff since the branch's starting commit against the three
   conditions. If one no longer holds, [upgrade](#upgrade).
2. Write the acceptance mapping, copying each identity from the project's own
   test output.
3. Run the two-axis review. No RED vouches for these tests, so the Spec axis
   gets the mapping and opens **every** mapped test: does it assert the AC, and
   would it fail without the behavior? It also checks the three conditions
   against the diff, and that no AC bundles several results.
4. After the approval, run `mulix verify` once. If only a mapped name was
   wrong, correct it and run again; mapping a different test needs the review
   again. After a real failure and its fix, continue from step 1.

## Pull request

Besides the sections of `mulix-archive`, the body carries what the human
confirms by merging:

- **Acceptance:** every AC in the spec's words, with its result from the final
  run and the tests that prove it.
- **Classification:** light, and why, from the spec's Assumptions.
- **Closes:** `Closes #N` for the Issue the request came from. `integration
  prepare` prints none, since the change published nothing.

After `archived`, `mulix tracker close all` has only the review's `deferred`
findings to write: one `needs-triage` Issue whose `## Parent` is the PR.

## Upgrade

The moment a condition breaks, because the change now touches a public
interface or needs a second task or a sixth AC, it is no longer light. Stop
there, however much is built, and keep the code.

1. Run `mulix amend specify --reason "<the condition that broke>" --dry-run`
   and follow the [amendment route](amendment.md). `light-ready` is closed from
   here on.
2. Write the full spec with `mulix-specify`. The human confirms it, and it
   leaves by `design-skipped` or `spec-complete`.
3. In tasks, give the behavior already written tasks of its own. Build closes
   each with `--stage check --reason "built while the change was light:
   <commits>"`, which the Spec axis reviews hardest. Everything after takes RED
   and GREEN as usual; never break working code to get a RED.
