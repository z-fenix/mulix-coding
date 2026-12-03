package cliutil

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/z-fenix/mulix-coding/internal/scaffold"
)

// contractFix tells the user how to make the host run a current mulix.
const contractFix = "Put a current mulix first on PATH in your shell profile, then start a new session: hosts run hooks and shell commands with the PATH they captured at session start (Codex takes it from the shell snapshot)."

// requireCLIContract refuses a project set up for a later CLI contract than
// this binary supports. An unreadable record only warns: mulix update owns
// install-state.json and reports damage to it.
func requireCLIContract(root string, diagnostics io.Writer) error {
	contract, err := projectContract(root)
	if err != nil {
		fmt.Fprintf(diagnostics, "mulix: warning: CLI contract not checked: %v\n", err)
		return nil
	}
	if contract != nil {
		return contractFailure(contract)
	}
	return nil
}

// projectContract returns the contract mismatch for root, if any, apart
// from errors reading the record.
func projectContract(root string) (*scaffold.ContractError, error) {
	err := scaffold.CheckCLIContract(root)
	var contract *scaffold.ContractError
	if errors.As(err, &contract) {
		return contract, nil
	}
	return nil, err
}

// contractFailure names the binary that actually ran, since the problem is
// usually which mulix PATH resolved, not the project.
func contractFailure(contract *scaffold.ContractError) error {
	return fmt.Errorf("%w. %s. %s", contract, ranBinary(), contractFix)
}

// contractReason is contractFailure without the fix, for a hook deny that
// states the fix as its next action.
func contractReason(contract *scaffold.ContractError) string {
	return contract.Error() + ". " + ranBinary() + "."
}

func ranBinary() string {
	return fmt.Sprintf("The mulix that ran is %s (version %s)", executablePath(), Version)
}

func executablePath() string {
	path, err := os.Executable()
	if err != nil {
		return "mulix"
	}
	return path
}
