package guard

import (
	"context"
	"fmt"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

// DeliveryApproved names the check for the human's delivery confirmation.
const DeliveryApproved = "delivery-approved"

// CheckApproval requires the human's delivery confirmation (ADR 0018) of the
// spec and task cards as they are now.
func CheckApproval(root string, s flow.State) error {
	if s.Approval == nil {
		return fmt.Errorf("the human has not confirmed this delivery: present the spec and its tasks, and on a clear yes run mulix approve")
	}
	changed, err := ChangedSinceApproval(root, s)
	if err != nil {
		return err
	}
	if len(changed) == 0 {
		return nil
	}
	next := "present the change to the human and run mulix approve again"
	if !flow.IsBefore(s.Phase, flow.PhaseBuild) {
		next = "amend the change with mulix amend and have the human confirm it again"
	}
	return fmt.Errorf("changed since the human confirmed this delivery: %s; restore the confirmed text, or %s", strings.Join(changed, ", "), next)
}

// ChangedSinceApproval lists the confirmed files whose text is no longer the
// one the human read.
func ChangedSinceApproval(root string, s flow.State) ([]string, error) {
	current, err := quality.ReadAmendmentInputs(s.QualityProject(root))
	if err != nil {
		return nil, err
	}
	return quality.ChangedInputs(s.Approval.Inputs, current), nil
}

// checkDeliveryApproved cannot be forced: recovery never stands in for the
// human's confirmation.
func checkDeliveryApproved(_ context.Context, root string, s flow.State) Result {
	r := qualityResult(DeliveryApproved, CheckApproval(root, s))
	r.BlocksRecovery = !r.Pass
	return r
}
