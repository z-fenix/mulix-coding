package integration_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/tracker"
	"gopkg.in/yaml.v3"
)

func TestStateValidatesLocalIntegrationEvidence(t *testing.T) {
	target := integration.Target{Kind: "local", BaseRef: deliveryRef, Repository: t.TempDir()}
	evidence := integration.Evidence{
		ResultOID: strings.Repeat("d", 40), ReceiptID: strings.Repeat("e", 32),
		Observed: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC),
	}
	var legacy *integration.State
	if err := legacy.Validate(false); err != nil {
		t.Fatalf("change without an integration record should still load: %v", err)
	}
	for _, tc := range []struct {
		name              string
		archived, invalid bool
		change            func(*integration.State)
	}{
		{name: "target selected", change: func(s *integration.State) { s.Candidate = nil }},
		{name: "prepared with exact pre-merge OID"},
		{name: "prepared by adoption", change: func(s *integration.State) { s.Candidate.Adopted, s.Candidate.BeforeOID = true, "" }},
		{name: "archived merge with its own receipt", archived: true},
		{name: "target is not a full ref", invalid: true, change: func(s *integration.State) { s.Target.BaseRef = "release/stable" }},
		{name: "target has a lock-file component", invalid: true, change: func(s *integration.State) { s.Target.BaseRef = "refs/heads/release.lock/stable" }},
		{name: "target repository is not pinned", invalid: true, change: func(s *integration.State) { s.Target.Repository = ".git" }},
		{name: "target mixes local and forge identity", invalid: true, change: func(s *integration.State) { s.Target.Forge = &tracker.Target{} }},
		{name: "unknown target kind", invalid: true, change: func(s *integration.State) { s.Target.Kind = "markdown" }},
		{name: "candidate is a branch name", invalid: true, change: func(s *integration.State) { s.Candidate.OID = "HEAD" }},
		{name: "candidate lacks its receipt", invalid: true, change: func(s *integration.State) { s.Candidate.ReceiptID = "" }},
		{name: "candidate lacks its checkout fingerprint", invalid: true, change: func(s *integration.State) { s.Candidate.Checkout = "" }},
		{name: "candidate has malformed contract fingerprint", invalid: true, change: func(s *integration.State) { s.Candidate.Contract = strings.Repeat("x", 64) }},
		{name: "candidate lacks tests fingerprint", invalid: true, change: func(s *integration.State) { s.Candidate.Tests = "" }},
		{name: "candidate has malformed Karate fingerprint", invalid: true, change: func(s *integration.State) { s.Candidate.Karate = "latest" }},
		{name: "ordinary candidate has no pre-merge OID", invalid: true, change: func(s *integration.State) { s.Candidate.BeforeOID = "" }},
		{name: "candidate both adopted and prepared", invalid: true, change: func(s *integration.State) { s.Candidate.Adopted = true }},
		{name: "local target has a forge request", invalid: true, change: func(s *integration.State) { s.Request = &integration.Request{ID: "42", Number: "7"} }},
		{name: "unarchived with evidence", invalid: true, change: func(s *integration.State) { s.Evidence = &evidence }},
		{name: "archived without evidence", archived: true, invalid: true, change: func(s *integration.State) { s.Evidence = nil }},
		{name: "archived without prepared candidate", archived: true, invalid: true, change: func(s *integration.State) { s.Candidate = nil }},
		{name: "archived with abbreviated result", archived: true, invalid: true, change: func(s *integration.State) { s.Evidence.ResultOID = "abcdef0" }},
		{name: "archived without result receipt", archived: true, invalid: true, change: func(s *integration.State) { s.Evidence.ReceiptID = "" }},
		{name: "archived without observation", archived: true, invalid: true, change: func(s *integration.State) { s.Evidence.Observed = time.Time{} }},
		{name: "local evidence claims a forge result", archived: true, invalid: true, change: func(s *integration.State) { s.Evidence.ForgeOID = strings.Repeat("e", 40) }},
		{name: "local evidence claims forge timestamp", archived: true, invalid: true, change: func(s *integration.State) { s.Evidence.MergedAt = evidence.Observed }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := integration.State{Target: target, Candidate: preparedLocalCandidate(strings.Repeat("a", 40), strings.Repeat("b", 40), false)}
			if tc.archived {
				proof := evidence
				s.Evidence = &proof
			}
			if tc.change != nil {
				tc.change(&s)
			}
			if err := s.Validate(tc.archived); (err != nil) != tc.invalid {
				t.Fatalf("Validate(archived=%v) = %v, want invalid=%v", tc.archived, err, tc.invalid)
			}
		})
	}
}

func savedForgeState(t *testing.T) integration.State {
	t.Helper()
	// A squash merge can have a different result OID from the verified candidate.
	const saved = `
target:
  kind: github
  base_ref: refs/heads/release/stable
  forge:
    kind: github
    host: example.invalid
    project: group/repo
    project_id: "41"
candidate:
  oid: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
  receipt_id: bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
  checkout: cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc
  contract: dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd
  tests: eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee
  karate: ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff
request:
  id: "911"
  number: "7"
evidence:
  result_oid: abcdef0123456789abcdef0123456789abcdef01
  receipt_id: bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
  observed_at: 2026-05-01T12:00:00Z
  merged_at: 2026-05-01T11:00:00Z
`
	var s integration.State
	if err := yaml.Unmarshal([]byte(saved), &s); err != nil {
		t.Fatalf("decode integration record: %v", err)
	}
	return s
}

func TestStateLoadsArchivedForgeEvidence(t *testing.T) {
	got := savedForgeState(t)
	want := integration.State{
		Target: integration.Target{Kind: "github", BaseRef: deliveryRef, Forge: &tracker.Target{
			Kind: "github", Host: "example.invalid", Project: "group/repo", ProjectID: "41",
		}},
		Candidate: &integration.Candidate{OID: strings.Repeat("a", 40), ReceiptID: strings.Repeat("b", 32),
			Checkout: strings.Repeat("c", 64), Contract: strings.Repeat("d", 64), Tests: strings.Repeat("e", 64), Karate: strings.Repeat("f", 64)},
		Request: &integration.Request{ID: "911", Number: "7"},
		Evidence: &integration.Evidence{ResultOID: "abcdef0123456789abcdef0123456789abcdef01", ReceiptID: strings.Repeat("b", 32),
			Observed: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC), MergedAt: time.Date(2026, 5, 1, 11, 0, 0, 0, time.UTC)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded integration record has wrong fields: target=%+v forge=%+v candidate=%+v request=%+v evidence=%+v", got.Target, got.Target.Forge, got.Candidate, got.Request, got.Evidence)
	}
	if err := got.Validate(true); err != nil {
		t.Fatalf("archived squash merge with exact forge evidence: %v", err)
	}
	got.Evidence.ForgeOID = strings.Repeat("9", 40)
	if err := got.Validate(true); err != nil {
		t.Fatalf("a result Git shows instead of the forge's: %v", err)
	}
	got.Evidence = nil
	if err := got.Validate(false); err != nil {
		t.Fatalf("linked request without merge evidence should remain unarchived: %v", err)
	}
}

func TestStateRejectsIncompleteForgeEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*integration.State)
	}{
		{"no forge identity", func(s *integration.State) { s.Target.Forge = nil }},
		{"forge identity has no immutable project ID", func(s *integration.State) { s.Target.Forge.ProjectID = "" }},
		{"forge identity has invalid project ID", func(s *integration.State) { s.Target.Forge.ProjectID = "group/repo" }},
		{"forge identity kind differs from target", func(s *integration.State) { s.Target.Forge.Kind = "gitlab" }},
		{"forge target also specifies local repository", func(s *integration.State) { s.Target.Repository = t.TempDir() }},
		{"forge candidate claims local pre-merge OID", func(s *integration.State) { s.Candidate.BeforeOID = strings.Repeat("a", 40) }},
		{"forge candidate claims local adoption", func(s *integration.State) { s.Candidate.Adopted = true }},
		{"request binding has no candidate", func(s *integration.State) { s.Candidate = nil; s.Evidence = nil }},
		{"request has non-positive ID", func(s *integration.State) { s.Request.ID = "0" }},
		{"request has non-decimal number", func(s *integration.State) { s.Request.Number = "7x" }},
		{"evidence has no request binding", func(s *integration.State) { s.Request = nil }},
		{"forge result is a branch name", func(s *integration.State) { s.Evidence.ForgeOID = "main" }},
		{"forge result repeats the result", func(s *integration.State) { s.Evidence.ForgeOID = s.Evidence.ResultOID }},
		{"evidence has no merge timestamp", func(s *integration.State) { s.Evidence.MergedAt = time.Time{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := savedForgeState(t)
			tc.change(&s)
			if err := s.Validate(s.Evidence != nil); err == nil {
				t.Fatal("invalid forge integration state accepted")
			}
		})
	}
}

func TestTargetEqualityComparesPinnedIdentity(t *testing.T) {
	forge := savedForgeState(t).Target
	decodedAgain := savedForgeState(t).Target
	if !forge.Equal(decodedAgain) {
		t.Fatal("the same stored identity should compare equal across reads")
	}
	decodedAgain.Forge.ProjectID = "42"
	if forge.Equal(decodedAgain) {
		t.Fatal("a replacement project with the same host and slug is a different target")
	}
	local := integration.Target{Kind: "local", BaseRef: deliveryRef, Repository: t.TempDir()}
	if !local.Equal(local) {
		t.Fatal("same local pinned target should compare equal")
	}
	for _, different := range []integration.Target{
		{Kind: "local", BaseRef: "refs/heads/main", Repository: local.Repository},
		{Kind: "local", BaseRef: deliveryRef, Repository: t.TempDir()},
		forge,
	} {
		if local.Equal(different) {
			t.Fatalf("different target compares equal: %+v", different)
		}
	}
}
