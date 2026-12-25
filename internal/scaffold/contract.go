package scaffold

import (
	"encoding/json"
	"fmt"
	"os"
)

// CLIContract is the compatibility level between this binary and the
// projects it sets up: their installed skills, hook entries, and the state
// those read and write. Setup and update record it in install-state.json.
// Raise it whenever a project set up or updated by this binary holds
// something an earlier binary would misread or let through unchecked, so
// that a binary with this check refuses the project instead of failing open.
//
// 2: tracker.json and change state may record autonomy, which
// contract-1 binaries reject as unknown fields.
//
// 3: change state may record a blocked review and a report digest rule on
// the final receipt (ADR 0006). Contract-2 binaries reject the new fields
// and would hash a report with a later review as changed.
//
// 4: new changes pin the runtime-issues-v2 layout (ADR 0009), whose
// documents and Issue timeline contract-3 binaries would misread.
//
// 5: a native task may record several RED->GREEN slices (ADR 0011). A
// contract-4 binary would refuse a GREEN that names more tests than its RED
// and would accept a RED whose named tests partly pass.
//
// 6: task receipts bind the suites they ran, not the whole quality policy,
// and amendments record their plan without the policy (ADR 0012). A
// contract-5 binary would judge those receipts and plans stale.
//
// 7: the quality policy may declare a preflight, change state may hold a
// named pre-review run (task 0, stage named), and a final run may carry
// suites reused from the previous one (ADR 0013). A contract-6 binary
// rejects the policy key and the stage, and would read a reused suite as
// one that ran.
//
// 8: an acceptance mapping may name a test no task registered, and the
// receipt marks it (ADR 0015). A contract-7 binary rejects the mark, and the
// mapping the installed verify skill now allows. It also rejects the baseline
// records and waivers in the state, and would fail a run that passed on them,
// and the policy's regression and the full backstop's records in the state,
// so it cannot archive a change without one, and the rounds and the human's
// decision in a blocked review, so it cannot go on without that decision.
//
// 9: change state may record the light track, whose changes have no task
// receipts and no Issue. A contract-8 binary rejects such a state,
// lacks the light-ready event the installed specify skill uses, and would
// demand the receipts.
//
// 10: verify has no named run (ADR 0017): the installed skill reviews first
// and reads the mapping from mulix handoff. A contract-9 binary prints no
// such list, and accepts a mapped test that never ran. A suite may declare its
// own preflight, and the state may hold the decision to owe one and what paid
// it after the merge. A contract-9 binary rejects both, and would archive
// without the owed suite if it did not. It also rejects the time each suite
// took in a receipt.
//
// 11: change state records the commit that finished each task and one final
// run, in place of a receipt per test run, and follows workflow v3: five phases
// for every change, with no classes (ADR 0018). The installed skills call mulix
// task done and the single-task event, which a contract-10 binary lacks. It
// also rejects the new state.
//
// 12: the first two re-reviews that block return to build without a human
// (ADR 0019), as the installed skills say. A contract-11 binary stops at the
// first of them and refuses to go on, and lacks tracker close --task, with which
// they close a finished task's Issue.
//
// 13: a final run may record a suite's first attempt or why its failure
// stands, and the quality policy may declare suites that run at the same time
// (ADR 0019). A contract-12 binary rejects both. The installed skills count on
// the second attempt, which it does not make.
//
// 14: the quality policy may declare a merge queue, shards, places and
// sensitive paths, and change state may hold a suite that ran named tests only or
// was left to the queue, and who approved the merge (ADR 0020). A contract-13
// binary rejects all of them. It would also merge, as the installed skills of its
// time say, without the full run that the queue makes first, and lacks the queue
// commands that the installed ones call.
const CLIContract = 14

// ContractError reports a project set up for a later CLI contract than this
// binary supports.
type ContractError struct {
	Project int
	Binary  int
}

func (e *ContractError) Error() string {
	return fmt.Sprintf("this project was set up for mulix CLI contract %d, but this mulix supports only contract %d", e.Project, e.Binary)
}

// ProjectCLIContract returns the CLI contract recorded in root's
// install-state.json. 0 means none: no install state, or one written before
// contracts existed. It reads only that field, so the hook and read commands
// do not depend on the rest of the file being valid; mulix update reports
// a damaged file.
func ProjectCLIContract(root string) (int, error) {
	full, err := projectFilePath(root, installStateRel)
	if err != nil {
		return 0, err
	}
	data, err := os.ReadFile(full)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("scaffold: reading %s: %w", installStateRel, err)
	}
	var record struct {
		CLIContract int `json:"cli_contract"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return 0, fmt.Errorf("scaffold: decoding %s: %w", installStateRel, err)
	}
	return record.CLIContract, nil
}

// CheckCLIContract returns a *ContractError when root was set up for a later
// CLI contract than this binary supports, and any error reading the record.
func CheckCLIContract(root string) error {
	project, err := ProjectCLIContract(root)
	if err != nil {
		return err
	}
	return checkContract(project)
}

func checkContract(project int) error {
	if project > CLIContract {
		return &ContractError{Project: project, Binary: CLIContract}
	}
	return nil
}
