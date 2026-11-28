package guard

import (
	"fmt"

	"github.com/z-fenix/mulix-coding/internal/flow"
)

func checkFeedbackTarget(s flow.State) error {
	if s.Archived {
		return fmt.Errorf("an archived change cannot return to build")
	}
	if s.Integration == nil {
		return fmt.Errorf("confirm the integration target before returning from pending archive")
	}
	return s.Integration.Target.Validate()
}
