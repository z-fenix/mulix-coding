package hook

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestPatchPaths(t *testing.T) {
	for _, tc := range []struct {
		name, patch string
		want        []string
	}{
		{"every header kind in order", "*** Begin Patch\n*** Add File: a.go\n+x\n*** Update File: b.go\n*** Move to: c/b.go\n@@\n-x\n+y\n*** Delete File: d.go\n*** End Patch\n", []string{"a.go", "b.go", "c/b.go", "d.go"}},
		{"markers tolerate surrounding whitespace and CRLF", "*** Begin Patch\r\n  *** Add File: dir/a b.go  \r\n+x\r\n*** End Patch\r\n", []string{"dir/a b.go"}},
		{"environment id and context are not paths", "*** Begin Patch\n*** Environment ID: dev\n*** Update File: /abs/x.go\n@@ func main\n x\n*** End Patch", []string{"/abs/x.go"}},
		{"a header without a path names nothing", "*** Begin Patch\n*** Add File: \n*** End Patch", nil},
		{"no header", "echo hello", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := PatchPaths(tc.patch); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("PatchPaths = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderCodex(t *testing.T) {
	if data, err := RenderCodex(Decision{Allow: true}); err != nil || data != nil {
		t.Fatalf("allow must write nothing, got %q %v", data, err)
	}
	for _, tc := range []struct {
		d    Decision
		want string
	}{
		{Decision{Reason: "src/x.go is outside specify.", Next: "Transition first."}, "src/x.go is outside specify. Next: Transition first."},
		{Decision{}, "mulix blocked this write."},
	} {
		data, err := RenderCodex(tc.d)
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			HookSpecificOutput struct{ HookEventName, PermissionDecision, PermissionDecisionReason string }
		}
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		if got := out.HookSpecificOutput; got.HookEventName != "PreToolUse" || got.PermissionDecision != "deny" || got.PermissionDecisionReason != tc.want {
			t.Fatalf("deny rendered %+v, want reason %q", got, tc.want)
		}
		if code := CodexExitCode(tc.d); code != 0 {
			t.Fatalf("Codex reads the decision from JSON; exit must be 0, got %d", code)
		}
	}
}
