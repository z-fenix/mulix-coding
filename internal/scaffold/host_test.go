package scaffold

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseHosts(t *testing.T) {
	tests := []struct {
		name    string
		values  []string
		want    []Host
		wantErr bool
	}{
		{name: "empty selects nothing", values: nil, want: nil},
		{name: "single host", values: []string{"claude"}, want: []Host{HostClaude}},
		{name: "codex", values: []string{"codex"}, want: []Host{HostCodex}},
		{name: "comma separated", values: []string{"claude,codex"}, want: []Host{HostClaude, HostCodex}},
		{name: "repeated flag", values: []string{"codex", "claude"}, want: []Host{HostCodex, HostClaude}},
		{name: "duplicates collapse", values: []string{"claude,codex", "codex"}, want: []Host{HostClaude, HostCodex}},
		{name: "case and space tolerant", values: []string{" CODEX "}, want: []Host{HostCodex}},
		{name: "retired dsh", values: []string{"claude,dsh"}, wantErr: true},
		{name: "empty segments ignored", values: []string{",claude,,"}, want: []Host{HostClaude}},
		{name: "unknown host", values: []string{"cursor"}, wantErr: true},
		{name: "unknown host in list", values: []string{"claude,cursor"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseHosts(tt.values)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected an error for %v, got hosts %v", tt.values, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseHosts(%v): %v", tt.values, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("ParseHosts(%v) = %v, want %v", tt.values, got, tt.want)
			}
		})
	}
}

func TestNormalizeHosts(t *testing.T) {
	t.Run("zero value defaults to claude", func(t *testing.T) {
		got, err := normalizeHosts(nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, []Host{HostClaude}) {
			t.Fatalf("normalizeHosts(nil) = %v, want [claude]", got)
		}
	})
	t.Run("empty slice defaults to claude", func(t *testing.T) {
		got, err := normalizeHosts([]Host{})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, []Host{HostClaude}) {
			t.Fatalf("normalizeHosts(empty) = %v, want [claude]", got)
		}
	})
	t.Run("explicit hosts pass through", func(t *testing.T) {
		got, err := normalizeHosts([]Host{HostCodex})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, []Host{HostCodex}) {
			t.Fatalf("normalizeHosts([codex]) = %v, want [codex]", got)
		}
	})
	t.Run("retired host names its replacement", func(t *testing.T) {
		_, err := normalizeHosts([]Host{HostDSH})
		if err == nil || !strings.Contains(err.Error(), "codex") {
			t.Fatalf("expected the retired host to be refused with codex named, got %v", err)
		}
	})
	t.Run("unknown host rejected", func(t *testing.T) {
		if _, err := normalizeHosts([]Host{"cursor"}); err == nil {
			t.Fatal("expected an error for an unknown host")
		}
	})
}

func TestHostSkillsDir(t *testing.T) {
	if got := HostClaude.skillsDir(); got != ".claude/skills" {
		t.Fatalf("claude skillsDir = %q", got)
	}
	if got := HostCodex.skillsDir(); got != ".agents/skills" {
		t.Fatalf("codex skillsDir = %q", got)
	}
	// The retired host keeps its directory so update can retire its files.
	if got := HostDSH.skillsDir(); got != ".dsh/skills" {
		t.Fatalf("dsh skillsDir = %q", got)
	}
}

func TestHostCapabilities(t *testing.T) {
	if HostClaude.writesBootstrap() || !HostCodex.writesBootstrap() {
		t.Fatal("only Codex writes the AGENTS.md bootstrap")
	}
}
