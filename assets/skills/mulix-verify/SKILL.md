---
name: mulix-verify
description: Use when the active change is in the verify phase, or archive evidence is stale before archiving.
---

# Verify phase

Map the acceptance criteria to tests, review the change, then run every suite once. The [shared rules](../mulix-using/references/shared-rules.md) apply throughout (including [evidence before claims](../mulix-using/references/shared-rules.md#evidence-before-claims)).

Read the spec, the approved task files and `.mulix/memory/constitution.md`, then run `mulix handoff`: once the current plan was reviewed, this is a [re-review](#a-re-review). An amendment starts over, with both axes.

## Map the acceptance criteria

Check `.mulix/quality.yaml` and `.mulix/quality.d/` against the real tests: every required unit, integration and final-artifact suite must be declared (see `.mulix/templates/quality-template.md`). When the constitution names an additional gate, run its procedure and record its inputs and actual results.

Write the acceptance mapping in `report_path`: under `## Acceptance mapping`, one ``- AC-001: `suite` `test identity` `` line per acceptance criterion, `; ` between tests. Map any test a suite runs; copy its identity from the suite's own output. Run `mulix handoff` again: the mapping is ready when no `report:` note is left. No suite runs before the review.

The report holds only this mapping, the result of a constitution gate, the review verdict, each red run's cause and the suites that did not run. Anything else you have to say goes into the PR.

## Review

Two-axis review of the changes since a fixed point, the change's target branch:

- **Standards**: does the code conform to this repo's documented coding standards?
- **Spec**: does the code faithfully implement the originating issue / spec?

Both axes run as **parallel sub-agents** so they don't pollute each other's context, then you classify their findings. Start every sub-agent with a fresh context window; it reviews its own axis directly and starts no further agents. Without sub-agents, run the axes one after the other here.

### 1. Pin the fixed point

The fixed point is the branch the change merges into: `base` of the quality policy, or else the project's default branch (`origin/main`).

The diff is `git diff --merge-base <fixed-point>` plus the untracked files (`git ls-files --others --exclude-standard`). List the commits with `git log <fixed-point>..HEAD --oneline`.

Before going further, confirm the fixed point resolves (`git rev-parse <fixed-point>`) and the diff is non-empty. A bad ref or empty diff should fail here, not inside two parallel sub-agents. If the diff holds work outside this change, stop and ask; never stage, commit, stash or switch. Leave the delivery unchanged from here until the verdict is recorded.

### 2. Identify the spec source

The spec at `spec_path` and the approved task files, with the acceptance mapping as `mulix handoff` lists it.

### 3. Identify the standards sources

Search the repo for every file that documents how code should be written. When `CODING_STANDARDS.md` or `CONTRIBUTING.md` exists, it must be on the list, and so must a constitution with rules in it.

On top of whatever the repo documents, the Standards axis always carries the **smell baseline** below: a fixed set of Fowler code smells (_Refactoring_, ch.3) that applies even when a repo documents nothing. Two rules bind it:

- **The repo overrides.** A documented repo standard always wins; where it endorses something the baseline would flag, suppress the smell.
- **Always a judgement call.** Each smell is a labelled heuristic ("possible Feature Envy"), never a hard violation. Like any standard here, skip anything tooling already enforces.

Each smell reads *what it is* → *how to fix*; match it against the diff:

- **Mysterious Name**: a function, variable, or type whose name doesn't reveal what it does or holds. → rename it; if no honest name comes, the design's murky.
- **Duplicated Code**: the same logic shape appears in more than one hunk or file in the change. → extract the shared shape, call it from both.
- **Feature Envy**: a method that reaches into another object's data more than its own. → move the method onto the data it envies.
- **Data Clumps**: the same few fields or params keep travelling together (a type wanting to be born). → bundle them into one type, pass that.
- **Primitive Obsession**: a primitive or string standing in for a domain concept that deserves its own type. → give the concept its own small type.
- **Repeated Switches**: the same `switch`/`if`-cascade on the same type recurs across the change. → replace with polymorphism, or one map both sites share.
- **Shotgun Surgery**: one logical change forces scattered edits across many files in the diff. → gather what changes together into one module.
- **Divergent Change**: one file or module is edited for several unrelated reasons. → split so each module changes for one reason.
- **Speculative Generality**: abstraction, parameters, or hooks added for needs the spec doesn't have. → delete it; inline back until a real need shows.
- **Message Chains**: long `a.b().c().d()` navigation the caller shouldn't depend on. → hide the walk behind one method on the first object.
- **Middle Man**: a class or function that mostly just delegates onward. → cut it, call the real target direct.
- **Refused Bequest**: a subclass or implementer that ignores or overrides most of what it inherits. → drop the inheritance, use composition.

### 4. Spawn both sub-agents in parallel

Issue both sub-agent calls together, in the foreground, and aggregate the reports they return.

**Standards sub-agent prompt** should include:

- Both diff commands and the commit list.
- The list of standards-source files you found in step 3, **plus the smell baseline from step 3** pasted in full (the sub-agent has no other access to it).
- The brief: "Report, per file/hunk where relevant, (a) every place the diff violates a documented standard: cite the standard (file + the rule); and (b) any baseline smell you spot: name it and quote the hunk. Distinguish hard violations from judgement calls: documented-standard breaches can be hard, but baseline smells are always judgement calls, and a documented repo standard overrides the baseline. Skip anything tooling enforces."

**Spec sub-agent prompt** should include:

- Both diff commands and the commit list.
- The full commit messages: `git log <fixed-point>..HEAD`.
- The paths of the spec and the task files, and the acceptance mapping.
- The brief: "Report: (a) requirements the spec asked for that are missing or partial; (b) behaviour in the diff that wasn't asked for (scope creep); (c) requirements that look implemented but where the implementation looks wrong; (d) open **every** mapped test: one that does not assert its AC, or that would still pass without the behaviour; (e) a `Ruling:` or `Provisional:` line in the commit messages that does not hold. Quote the spec line for each finding."

Give both briefs, and a re-review's, the [grounds](references/review-verdict.md#grounds) that a finding about a wrong result needs to block.

### A re-review

Run the Spec sub-agent alone, on the files that `mulix handoff` lists under `re-review`, since the revision it names. Give it every blocking finding of the round before, Standards ones too, or a red final run's failing suites. It reviews only that increment and [states each finding's result](references/review-verdict.md#a-re-review).

### 5. Record the verdict

Open the citation and the grounds of each finding and classify it: [review verdict](references/review-verdict.md). Do **not** merge or rerank findings, because the two axes are deliberately separate (see _Why two axes_). Edit `report_path` only inside the `mulix-review` fence; any other edit makes an existing final run stale.

```mulix-review
reviewer: both review session references
result: approved
axes:
  standards: approved
  spec: approved
blocking: []
deferred: []
```

Run `mulix review`, for `result: blocked` too. If the delivery changed since the review, review the change instead of recording.

## Why two axes

A change can pass one axis and fail the other:

- Code that follows every standard but implements the wrong thing → **Standards pass, Spec fail.**
- Code that does exactly what the issue asked but breaks the project's conventions → **Spec pass, Standards fail.**

Reporting them separately stops one axis from masking the other.

## Leave

- **Approved:** run `mulix verify` once: every suite, in its scope, and every mapped test.
  - Green: `mulix state transition verify-pass`.
  - Red: [record the cause](references/runs.md). Then correct a wrong mapped name and run again, or `mulix state transition verify-fail`; once fixed, re-review that increment first. If only tests the change did not break are red, [take the baseline record, then ask](references/waivers.md): only a human may waive one.
  - `did not finish`: [no test failed](references/runs.md), so run it again.
  - `preflight failed: suite …`: only a human may [owe it](references/owed.md).
  - With `queue: true` it runs the change's own tests; [the queue runs all](references/runs.md#with-a-merge-queue).
- **Blocked:** `mulix state transition verify-fail`; build fixes every listed finding in one batch, then this phase re-reviews.
- **Blocked on the third re-review:** mulix stops here. Only a human may choose [how it goes on](references/review-verdict.md#waivers-and-repeated-blocks).

A sync failure is not a test result. After `verify-pass`, an edit or new revision needs `mulix verify` again (red: `verify-fail`); feedback, or a return from the queue, follows `mulix-archive`.
