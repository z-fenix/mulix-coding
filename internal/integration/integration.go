package integration

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

const basePrefix = "refs/heads/"

type Target struct {
	Kind       string          `json:"kind" yaml:"kind"`
	BaseRef    string          `json:"base_ref" yaml:"base_ref"`
	Repository string          `json:"repository,omitempty" yaml:"repository,omitempty"`
	Forge      *tracker.Target `json:"forge,omitempty" yaml:"forge,omitempty"`
}

type Candidate struct {
	OID       string `yaml:"oid"`
	ReceiptID string `yaml:"receipt_id"`
	Checkout  string `yaml:"checkout"`
	Contract  string `yaml:"contract"`
	Tests     string `yaml:"tests"`
	Karate    string `yaml:"karate,omitempty"`
	BeforeOID string `yaml:"before_oid,omitempty"`
	Adopted   bool   `yaml:"adopted,omitempty"`
}

type Request struct {
	ID     string `yaml:"id"`
	Number string `yaml:"number"`
}

type Evidence struct {
	ResultOID string `yaml:"result_oid"`
	// ForgeOID is the result the forge names when Git shows another one in the
	// target branch (ADR 0020).
	ForgeOID  string    `yaml:"forge_oid,omitempty"`
	ReceiptID string    `yaml:"receipt_id"`
	Observed  time.Time `yaml:"observed_at"`
	MergedAt  time.Time `yaml:"merged_at,omitempty"`
}

// Who approved a merge through the merge queue (ADR 0020).
const (
	ApprovedByHuman        = "human"
	ApprovedByConstitution = "constitution"
)

// Approval lets the prepared candidate merge through the merge queue.
type Approval struct {
	By string `yaml:"by"`
	// Words are the human's own, or the standing approval in the constitution
	// of the target branch.
	Words string `yaml:"words"`
	// Reasons are why the change needed an approval of its own; a human's
	// covers these and no other.
	Reasons []string  `yaml:"reasons,omitempty"`
	At      time.Time `yaml:"at"`
}

type State struct {
	Target    Target     `yaml:"target"`
	Candidate *Candidate `yaml:"candidate,omitempty"`
	Request   *Request   `yaml:"request,omitempty"`
	// ApprovalReasons are the reasons for an approval of the change's own that
	// mulix has listed for the human (ADR 0020).
	ApprovalReasons []string  `yaml:"approval_reasons,omitempty"`
	Approval        *Approval `yaml:"approval,omitempty"`
	Evidence        *Evidence `yaml:"evidence,omitempty"`
}

func NewTarget(ctx context.Context, root, kind, base, host, project string) (Target, error) {
	ref := base
	if !strings.HasPrefix(ref, basePrefix) {
		ref = basePrefix + base
	}
	if !validBase(ref) {
		return Target{}, fmt.Errorf("integration requires an exact target branch")
	}
	t := Target{Kind: kind, BaseRef: ref}
	switch kind {
	case "local":
		if host != "" || project != "" {
			return Target{}, fmt.Errorf("a local Git target cannot have a forge host or project")
		}
		repo, err := gitread.Repository(ctx, root)
		if err != nil {
			return Target{}, err
		}
		if _, err := gitread.BranchTip(ctx, root, ref); err != nil {
			return Target{}, fmt.Errorf("target branch %q is not a local commit ref: %w", ref, err)
		}
		t.Repository = repo
	case "github", "gitlab":
		checked, err := (tracker.Client{}).Probe(ctx, tracker.Target{Kind: kind, Host: strings.ToLower(host), Project: project})
		if err != nil {
			return Target{}, err
		}
		t.Forge = &checked
	default:
		return Target{}, fmt.Errorf("integration target must be local, github, or gitlab")
	}
	return t, t.Validate()
}

func (t Target) Validate() error {
	if !validBase(t.BaseRef) {
		return fmt.Errorf("invalid integration target branch")
	}
	switch t.Kind {
	case "local":
		if !filepath.IsAbs(t.Repository) || t.Forge != nil || strings.ContainsRune(t.Repository, '\x00') {
			return fmt.Errorf("local integration requires a pinned Git repository")
		}
	case "github", "gitlab":
		if t.Repository != "" || t.Forge == nil || t.Forge.Kind != t.Kind || t.Forge.ProjectID == "" || t.Forge.Validate() != nil {
			return fmt.Errorf("forge integration requires a verified target repository")
		}
	default:
		return fmt.Errorf("invalid integration target kind")
	}
	return nil
}

func (t Target) Equal(other Target) bool {
	if t.Kind != other.Kind || t.BaseRef != other.BaseRef || t.Repository != other.Repository {
		return false
	}
	if t.Forge == nil || other.Forge == nil {
		return t.Forge == other.Forge
	}
	return *t.Forge == *other.Forge
}

func (t Target) String() string {
	if t.Forge != nil {
		return fmt.Sprintf("%s %s/%s (ID %s) %s", t.Kind, t.Forge.Host, t.Forge.Project, t.Forge.ProjectID, t.BaseRef)
	}
	return fmt.Sprintf("local %q %s", t.Repository, t.BaseRef)
}

func (s *State) Validate(archived bool) error {
	if s == nil {
		return nil
	}
	if err := s.Target.Validate(); err != nil {
		return err
	}
	if c := s.Candidate; c != nil {
		if !gitread.IsOID(c.OID) || !lowerHex(c.ReceiptID, 32) || !lowerHex(c.Checkout, 64) || !lowerHex(c.Contract, 64) || !lowerHex(c.Tests, 64) || (c.Karate != "" && !lowerHex(c.Karate, 64)) {
			return fmt.Errorf("invalid prepared integration candidate")
		}
		if s.Target.Kind == "local" {
			if (c.Adopted && c.BeforeOID != "") || (!c.Adopted && !gitread.IsOID(c.BeforeOID)) {
				return fmt.Errorf("local candidate needs the pre-merge ref or explicit adoption")
			}
		} else if c.BeforeOID != "" || c.Adopted {
			return fmt.Errorf("forge candidate cannot carry a local preparation record")
		}
	}
	if r := s.Request; r != nil {
		if s.Candidate == nil || s.Target.Forge == nil || !positiveNumber(r.ID) || !positiveNumber(r.Number) {
			return fmt.Errorf("invalid integration request binding")
		}
	}
	if a := s.Approval; a != nil {
		if s.Candidate == nil || (a.By != ApprovedByHuman && a.By != ApprovedByConstitution) || strings.TrimSpace(a.Words) == "" || a.At.IsZero() || a.By == ApprovedByConstitution && len(a.Reasons) > 0 {
			return fmt.Errorf("invalid approval of the merge")
		}
	}
	if e := s.Evidence; e != nil {
		if !archived || s.Candidate == nil || !gitread.IsOID(e.ResultOID) || !lowerHex(e.ReceiptID, 32) || e.Observed.IsZero() ||
			(e.ForgeOID != "" && (s.Target.Forge == nil || !gitread.IsOID(e.ForgeOID) || e.ForgeOID == e.ResultOID)) ||
			(s.Target.Forge != nil && (s.Request == nil || e.MergedAt.IsZero())) || (s.Target.Forge == nil && !e.MergedAt.IsZero()) {
			return fmt.Errorf("invalid archived integration evidence")
		}
	} else if archived {
		return fmt.Errorf("archived integration is missing its evidence")
	}
	return nil
}

func (t Target) LocalTip(ctx context.Context, root string) (string, error) {
	repo, err := gitread.Repository(ctx, root)
	if err != nil {
		return "", err
	}
	if t.Kind != "local" || repo != t.Repository {
		return "", fmt.Errorf("current Git repository is not the pinned local target")
	}
	tip, err := gitread.BranchTip(ctx, root, t.BaseRef)
	if err != nil {
		return "", fmt.Errorf("cannot read pinned target ref %q: %w", t.BaseRef, err)
	}
	return tip, nil
}

// IntegratedLocalResult is the commit with which the local target took in the
// candidate. The target may have moved on since, with other changes.
func (s State) IntegratedLocalResult(ctx context.Context, root string) (string, error) {
	tip, err := s.Target.LocalTip(ctx, root)
	if err != nil {
		return "", err
	}
	c := s.Candidate
	if c == nil {
		return "", fmt.Errorf("prepare the verified integration candidate first")
	}
	if !c.Adopted {
		advanced, err := gitread.IsAncestor(ctx, root, c.BeforeOID, tip)
		if err != nil {
			return "", err
		}
		if tip == c.BeforeOID || !advanced {
			return "", fmt.Errorf("target has not advanced from the pre-merge ref")
		}
	}
	integrated, err := gitread.IsAncestor(ctx, root, c.OID, tip)
	if err != nil {
		return "", err
	}
	if !integrated {
		return "", fmt.Errorf("verified candidate has not entered the pinned target branch")
	}
	return gitread.EnteredAt(ctx, root, c.OID, tip)
}

// SetForgeResult records where the candidate entered the target branch, which
// this clone has at tip. Git tells: one push may bring in several requests, and
// the forge need not say which of its commits took in this one (ADR 0020). What
// the forge reported counts only where Git cannot find the candidate, as after a
// squash or a rebase, and is kept beside Git's answer when it is another.
func (s State) SetForgeResult(ctx context.Context, root, tip, reported string, e *Evidence) error {
	if s.Candidate == nil {
		return fmt.Errorf("prepare the verified integration candidate first")
	}
	in, err := gitread.IsAncestor(ctx, root, s.Candidate.OID, tip)
	if err != nil {
		return err
	}
	if !in {
		on, err := gitread.IsAncestor(ctx, root, reported, tip)
		if err != nil {
			return fmt.Errorf("look for %s, which the forge names as the merge result, on the target branch at %s: %w", reported, tip, err)
		}
		if !on {
			return fmt.Errorf("the target branch, at %s, holds neither the candidate %s nor %s, which the forge names as its merge result", tip, s.Candidate.OID, reported)
		}
		e.ResultOID, e.ForgeOID = reported, ""
		return nil
	}
	result, err := gitread.EnteredAt(ctx, root, s.Candidate.OID, tip)
	if err != nil {
		return err
	}
	if e.ResultOID, e.ForgeOID = result, ""; result != reported {
		e.ForgeOID = reported
	}
	return nil
}

func (s State) ReadRequest(ctx context.Context, number string) (tracker.IntegrationRequest, error) {
	if s.Target.Forge == nil || s.Candidate == nil {
		return tracker.IntegrationRequest{}, fmt.Errorf("prepare a verified candidate and forge target before linking a request")
	}
	r, err := (tracker.Client{}).ReadIntegrationRequest(ctx, *s.Target.Forge, number)
	if err != nil {
		return r, err
	}
	if basePrefix+r.Base != s.Target.BaseRef || r.HeadOID != s.Candidate.OID {
		return r, fmt.Errorf("request does not match the pinned base and verified candidate")
	}
	return r, nil
}

func validBase(ref string) bool {
	base, ok := strings.CutPrefix(ref, basePrefix)
	if !ok || base == "" || strings.HasSuffix(base, ".") || strings.Contains(base, "..") || strings.Contains(base, "@{") ||
		strings.ContainsAny(base, "~^:?*[\\") || strings.ContainsFunc(base, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return false
	}
	for part := range strings.SplitSeq(base, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func lowerHex(s string, n int) bool { return len(s) == n && strings.Trim(s, "0123456789abcdef") == "" }
func positiveNumber(s string) bool {
	return s != "" && s[0] >= '1' && s[0] <= '9' && strings.Trim(s, "0123456789") == ""
}
