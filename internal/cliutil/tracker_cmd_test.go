package cliutil

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/layout"
	"github.com/z-fenix/mulix-coding/internal/lockfile"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

const fakeTrackerRepoURL = "https://tracker.example.test/api/v3/repos/team/project"

// Native specs (ADR 0009): the H1 is the Issue title, the rest its body.
const (
	nativeSpecHead  = "# Spec: value returns two\n\n## Problem Statement\n\nCallers cannot get two.\n\n## Solution\n\nReturn two.\n\n## User Stories\n\n1. As a caller, I want two, so that I can use it.\n\n## Acceptance criteria\n\n- **AC-001** (US 1) "
	nativeSpecTail  = "\n\n## Implementation Decisions\n\n- The value module returns two.\n\n## Testing Decisions\n\n- **Value seam**: the public function.\n\n## Out of Scope\n\n- Other values.\n\n## Further Notes\n\n- None.\n"
	fakeTrackerSpec = nativeSpecHead + "Value returns exactly two." + nativeSpecTail
	// fakeTrackerSpecBody is what the spec Issue's body carries after its marker.
	fakeTrackerSpecBody = "## Problem Statement" + "\n\nCallers cannot get two.\n\n## Solution\n\nReturn two.\n\n## User Stories\n\n1. As a caller, I want two, so that I can use it.\n\n## Acceptance criteria\n\n- **AC-001** (US 1) Value returns exactly two." + nativeSpecTail
)

type fakeHostedIssue struct {
	ID      int      `json:"id"`
	Number  int      `json:"number"`
	NodeID  string   `json:"node_id"`
	Repo    string   `json:"repository_url"`
	Title   string   `json:"title"`
	Body    string   `json:"body"`
	Status  string   `json:"state"`
	Labels  []string `json:"labels"`
	Replies int      `json:"comments"`
	Reason  string   `json:"state_reason,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

// The fake persists independent provider state, including when a POST accepts
// the issue but the CLI process exits unsuccessfully before returning its ID.
func init() {
	dir := os.Getenv("MULIX_TRACKER_WORKFLOW_FAKE")
	if dir == "" || os.Args[len(os.Args)-1] == "web-suite" || os.Args[len(os.Args)-1] == "environment" || os.Args[len(os.Args)-1] == "tree-suite" { // a suite of the fixture or its preflight, not the forge
		return
	}
	args := os.Args[1:]
	if len(args) < 4 || args[0] != "api" || args[2] != "--hostname" || args[3] != "tracker.example.test" {
		os.Exit(2)
	}
	logFakeTrackerCall(dir, "calls", strings.Join(args, " "))
	if os.Getenv("MULIX_TRACKER_WORKFLOW_OFFLINE") != "" {
		os.Exit(1)
	}
	gitlab := strings.HasPrefix(filepath.Base(os.Args[0]), "glab")
	project, endpoint, query := "repos/team/project", "repos/team/project/issues", "?state=all&per_page=100"
	if gitlab {
		project, endpoint, query = "projects/team%2Fproject", "projects/42/issues", "?scope=all&state=all&per_page=100"
	}
	if args[1] == project && len(args) == 4 {
		fmt.Printf(`{"id":%s,"node_id":"R_fake_project","full_name":"team/project","path_with_namespace":"team/project","default_branch":"main"}`, os.Getenv("MULIX_TRACKER_WORKFLOW_PROJECT"))
		os.Exit(0)
	}
	if !gitlab && args[1] == "repos/team/project/pulls/5" && len(args) == 4 {
		if p := os.Getenv("MULIX_TRACKER_WORKFLOW_EDIT_ON_PR_READ"); p != "" {
			if err := os.WriteFile(p, []byte("package fixture\n// changed during the lookup\n"), 0644); err != nil {
				os.Exit(2)
			}
		}
		response, err := os.ReadFile(filepath.Join(dir, "pull.json"))
		if err != nil {
			os.Exit(1)
		}
		_, _ = os.Stdout.Write(response)
		os.Exit(0)
	}
	if number, ok := strings.CutPrefix(args[1], "repos/team/project/pulls/"); !gitlab && ok && len(args) == 4 {
		fakePull(dir, number)
	}
	if !gitlab && len(args) == 4 && fakeWorkflow(dir, args[1]) {
		os.Exit(0)
	}
	file := filepath.Join(dir, "issues.json")
	data, err := os.ReadFile(file)
	var issues []fakeHostedIssue
	if err != nil || json.Unmarshal(data, &issues) != nil {
		os.Exit(2)
	}
	if args[1] == endpoint+query && strings.Join(args[4:], " ") == "--paginate" {
		rows := make([]any, 0, len(issues))
		// A listing that lags a create omits the new Issue; GET still has it.
		lagging := os.Getenv("MULIX_TRACKER_WORKFLOW_LIST_LAG")
		for _, issue := range issues {
			if strconv.Itoa(issue.Number) == lagging {
				continue
			}
			rows = append(rows, fakeIssueResponse(issue, gitlab))
		}
		_ = json.NewEncoder(os.Stdout).Encode(rows)
		os.Exit(0)
	}
	if gitlab && args[1] == "projects/42/labels?search=ready-for-agent&include_ancestor_groups=true&per_page=100" && strings.Join(args[4:], " ") == "--paginate" {
		if os.Getenv("MULIX_TRACKER_WORKFLOW_NO_LABEL") != "" {
			fmt.Println("[]")
		} else {
			fmt.Println(`[{"id":8,"name":"ready-for-agent-later"},{"id":7,"name":"ready-for-agent"}]`)
		}
		os.Exit(0)
	}
	if gitlab && args[1] == "projects/42/labels?search=needs-triage&include_ancestor_groups=true&per_page=100" && strings.Join(args[4:], " ") == "--paginate" {
		if os.Getenv("MULIX_TRACKER_WORKFLOW_NO_TRIAGE_LABEL") != "" {
			fmt.Println("[]")
		} else {
			fmt.Println(`[{"id":9,"name":"needs-triage"}]`)
		}
		os.Exit(0)
	}
	for _, issue := range issues {
		route := endpoint + "/" + strconv.Itoa(issue.Number) + "/comments?per_page=100"
		if gitlab {
			route = endpoint + "/" + strconv.Itoa(issue.Number) + "/notes?per_page=100"
		}
		if args[1] == route && strings.Join(args[4:], " ") == "--paginate" {
			notes := []map[string]string{}
			for _, body := range issue.Notes {
				notes = append(notes, map[string]string{"body": body})
			}
			_ = json.NewEncoder(os.Stdout).Encode(notes)
			os.Exit(0)
		}
	}
	callOptions := strings.Join(args[4:], " ")
	if gitlab && args[1] == "graphql" && len(args) >= 8 && args[4] == "-f" && args[6] == "-f" {
		query, id := strings.TrimPrefix(args[5], "query="), strings.TrimPrefix(args[7], "id=")
		if strings.Contains(query, "WorkItemWidgetLinkedItems") && len(args) == 8 {
			fakeReadLinks(dir, id, true)
		}
		if strings.Contains(query, "workItemAddLinkedItems(") && len(args) == 12 {
			fakeAddLink(dir, id, strings.TrimPrefix(args[9], "target="), strings.TrimPrefix(args[11], "type="), "workItemAddLinkedItems", true)
		}
		if strings.Contains(query, "createNote(") && len(args) == 10 && args[8] == "-f" {
			fakeComment(dir, file, issues, id, strings.TrimPrefix(args[9], "body="), true)
		}
	}
	if gitlab && args[1] == "graphql" && len(args) == 8 && args[4] == "-f" && args[6] == "-f" && strings.Contains(args[5], "workItemUpdate(input:{id:$id,stateEvent:CLOSE})") {
		fakeCloseIssue(dir, file, issues, strings.TrimPrefix(args[7], "id="), "", gitlab)
	}
	if gitlab && args[1] == "graphql" && len(args) == 8 && args[4] == "-f" && args[6] == "-f" && strings.Contains(args[5], "workItemUpdate(input:{id:$id,stateEvent:REOPEN})") {
		fakeSetIssueState(dir, file, issues, strings.TrimPrefix(args[7], "id="), "open", "", gitlab)
	}
	if (args[1] == "graphql" && !gitlab || args[1] == endpoint && gitlab) && callOptions == "--method POST --input - --header Content-Type: application/json" {
		var request struct {
			Query       string         `json:"query"`
			Variables   map[string]any `json:"variables"`
			Title       string         `json:"title"`
			Description string         `json:"description"`
			Labels      string         `json:"labels"`
		}
		if json.NewDecoder(os.Stdin).Decode(&request) != nil {
			os.Exit(2)
		}
		variable := func(name string) string {
			v, _ := request.Variables[name].(string)
			return v
		}
		if !gitlab && strings.Contains(request.Query, "label(name:$name)") {
			label := "null"
			switch {
			case variable("repository") != "R_fake_project":
			case variable("name") == tracker.ReadyLabel && os.Getenv("MULIX_TRACKER_WORKFLOW_NO_LABEL") == "":
				label = `{"id":"LA_ready","name":"ready-for-agent"}`
			case variable("name") == TriageLabel && os.Getenv("MULIX_TRACKER_WORKFLOW_NO_TRIAGE_LABEL") == "":
				label = `{"id":"LA_triage","name":"needs-triage"}`
			}
			fmt.Printf(`{"data":{"node":{"label":%s}}}`, label)
			os.Exit(0)
		}
		if !gitlab && strings.Contains(request.Query, "subIssues(first:100)") {
			fakeReadLinks(dir, variable("issue"), false)
		}
		if !gitlab && strings.Contains(request.Query, "addSubIssue(") {
			fakeAddLink(dir, variable("issue"), variable("child"), "RELATED", "addSubIssue", false)
		}
		if !gitlab && strings.Contains(request.Query, "addBlockedBy(") {
			fakeAddLink(dir, variable("issue"), variable("blocker"), "BLOCKED_BY", "addBlockedBy", false)
		}
		if !gitlab && strings.Contains(request.Query, "closeIssue(input:{issueId:$issue})") {
			fakeCloseIssue(dir, file, issues, variable("issue"), "", gitlab)
		}
		if !gitlab && strings.Contains(request.Query, "closeIssue(input:{issueId:$issue,stateReason:NOT_PLANNED})") {
			fakeCloseIssue(dir, file, issues, variable("issue"), "not_planned", gitlab)
		}
		if !gitlab && strings.Contains(request.Query, "reopenIssue(input:{issueId:$issue})") {
			fakeSetIssueState(dir, file, issues, variable("issue"), "open", "", gitlab)
		}
		if !gitlab && strings.Contains(request.Query, "addComment(input:{subjectId:$issue,body:$body})") {
			fakeComment(dir, file, issues, variable("issue"), variable("body"), gitlab)
		}
		logFakeTrackerCall(dir, "posts", "POST")
		issue := fakeHostedIssue{Title: request.Title, Body: request.Description}
		if request.Labels != "" {
			issue.Labels = strings.Split(request.Labels, ",")
		}
		if !gitlab {
			if !strings.Contains(request.Query, "createIssue(") || variable("repository") != "R_fake_project" {
				os.Exit(2)
			}
			issue.Title, issue.Body = variable("title"), variable("body")
			labels, _ := request.Variables["labels"].([]any)
			for _, id := range labels {
				switch id {
				case "LA_ready":
					issue.Labels = append(issue.Labels, tracker.ReadyLabel)
				case "LA_triage":
					issue.Labels = append(issue.Labels, TriageLabel)
				default:
					os.Exit(2)
				}
			}
		}
		if issue.Title == "" || issue.Body == "" {
			os.Exit(2)
		}
		// Observe the durable intent inside the child before accepting anything.
		current, err := state.Load(os.Getenv("MULIX_TRACKER_WORKFLOW_ROOT"), os.Getenv("MULIX_TRACKER_WORKFLOW_CHANGE"))
		if err != nil || current.Tracker == nil || current.Tracker.Target.ProjectID != "42" {
			os.Exit(2)
		}
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ReplaceAll(issue.Body, "\r\n", "\n"))))
		// The follow-up Issue has no publication intent; its marker is its
		// identity (ADR 0009).
		intentSaved := strings.HasPrefix(issue.Body, current.Tracker.EventMarker("triage")+"\n")
		for n, m := range current.Tracker.Issues {
			if !m.Published() && m.PublishDigest == digest && strings.HasPrefix(issue.Body, current.Tracker.Marker(n)+"\n") {
				intentSaved = true
			}
		}
		if !intentSaved {
			os.Exit(2)
		}
		issue.ID, issue.Number, issue.Repo, issue.Status = 910+len(issues), 10+len(issues), fakeTrackerRepoURL, "open"
		issue.NodeID = "I_fake_" + strconv.Itoa(issue.Number)
		listed := issue
		if os.Getenv("MULIX_TRACKER_WORKFLOW_REPLACE_RECEIPT") == strconv.Itoa(issue.Number) {
			listed.ID, listed.Number, listed.NodeID = issue.ID+1, issue.Number+1, "I_substitute"
		}
		issues = append(issues, listed)
		data, err := json.Marshal(issues)
		if err != nil || os.WriteFile(file, data, 0600) != nil {
			os.Exit(2)
		}
		if os.Getenv("MULIX_TRACKER_WORKFLOW_LOST_NUMBER") == strconv.Itoa(issue.Number) {
			fmt.Fprintln(os.Stderr, "connection lost: fake-sensitive-token")
			os.Exit(1)
		}
		if gitlab {
			_ = json.NewEncoder(os.Stdout).Encode(fakeIssueResponse(issue, true))
		} else {
			fmt.Printf(`{"data":{"createIssue":{"issue":{"id":%q,"number":%d}}}}`, issue.NodeID, issue.Number)
		}
		os.Exit(0)
	}
	for _, issue := range issues {
		if args[1] == endpoint+"/"+strconv.Itoa(issue.Number) && len(args) == 4 {
			if p := os.Getenv("MULIX_TRACKER_WORKFLOW_EDIT_ON_GET"); p != "" {
				if err := os.WriteFile(p, []byte(fakeTrackerSpec+"\nEditor answer.\n"), 0644); err != nil {
					os.Exit(2)
				}
			}
			_ = json.NewEncoder(os.Stdout).Encode(fakeIssueResponse(issue, gitlab))
			os.Exit(0)
		}
	}
	os.Exit(1)
}

// fakeWorkflow answers what archive asks about the ci.yml workflow: its runs
// from runs.json, how commits relate from compare.json, which maps a commit to
// its status after the merge result, and a run's jobs from jobs-ID.json.
func fakeWorkflow(dir, endpoint string) bool {
	const repo = "repos/team/project/"
	read := func(name, missing string) []byte {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return []byte(missing)
		}
		return data
	}
	switch rest, _ := strings.CutPrefix(endpoint, repo); {
	case strings.HasPrefix(rest, "actions/workflows/ci.yml/runs?"):
		_, _ = os.Stdout.Write(read("runs.json", `{"workflow_runs":[]}`))
	case strings.HasPrefix(rest, "compare/"):
		var statuses map[string]string
		_ = json.Unmarshal(read("compare.json", "{}"), &statuses)
		_, head, _ := strings.Cut(strings.TrimSuffix(rest, "?per_page=1"), "...")
		status, ok := statuses[head]
		if !ok {
			os.Exit(1)
		}
		fmt.Printf(`{"status":%q}`, status)
	case strings.HasPrefix(rest, "actions/runs/") && strings.HasSuffix(rest, "/jobs?per_page=100"):
		id := strings.TrimSuffix(strings.TrimPrefix(rest, "actions/runs/"), "/jobs?per_page=100")
		_, _ = os.Stdout.Write(read("jobs-"+id+".json", `{"jobs":[{"steps":[{"name":"Set up job"}]}]}`))
	default:
		return false
	}
	return true
}

type fakeLinkStore struct {
	Children map[string][]string `json:"children"`
	Blockers map[string][]string `json:"blockers"`
}

func loadFakeLinks(dir string) fakeLinkStore {
	l := fakeLinkStore{Children: map[string][]string{}, Blockers: map[string][]string{}}
	if data, err := os.ReadFile(filepath.Join(dir, "links.json")); err == nil && json.Unmarshal(data, &l) != nil {
		os.Exit(2)
	}
	return l
}

// fakeReadLinks answers a provider's link listing for one Issue.
func fakeReadLinks(dir, id string, gitlab bool) {
	l := loadFakeLinks(dir)
	type node struct {
		ID string `json:"id"`
	}
	if !gitlab {
		nodes := func(ids []string) map[string][]node {
			out := []node{}
			for _, id := range ids {
				out = append(out, node{id})
			}
			return map[string][]node{"nodes": out}
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"data": map[string]any{"node": map[string]any{"subIssues": nodes(l.Children[id]), "blockedBy": nodes(l.Blockers[id])}}})
		os.Exit(0)
	}
	var items []map[string]any
	for kind, ids := range map[string][]string{"RELATED": l.Children[id], "BLOCKED_BY": l.Blockers[id]} {
		for _, target := range ids {
			items = append(items, map[string]any{"linkType": kind, "workItem": node{target}})
		}
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"data": map[string]any{"workItem": map[string]any{"id": id, "widgets": []any{map[string]any{}, map[string]any{"linkedItems": map[string]any{"nodes": items}}}}}})
	os.Exit(0)
}

// fakeAddLink records one link, or fails it on request to leave links pending.
func fakeAddLink(dir, from, to, kind, operation string, gitlab bool) {
	logFakeTrackerCall(dir, "links", kind+" "+from+" "+to)
	if os.Getenv("MULIX_TRACKER_WORKFLOW_LINK_FAIL") != "" {
		fmt.Fprintln(os.Stderr, "link failed: fake-sensitive-token")
		os.Exit(1)
	}
	l := loadFakeLinks(dir)
	if kind == "RELATED" {
		l.Children[from] = append(l.Children[from], to)
	} else {
		l.Blockers[from] = append(l.Blockers[from], to)
	}
	data, err := json.Marshal(l)
	if err != nil || os.WriteFile(filepath.Join(dir, "links.json"), data, 0600) != nil {
		os.Exit(2)
	}
	if gitlab {
		fmt.Printf(`{"data":{"workItemAddLinkedItems":{"workItem":{"id":%q},"errors":[]}}}`, from)
	} else {
		fmt.Printf(`{"data":{%q:{"issue":{"id":%q}}}}`, operation, from)
	}
	os.Exit(0)
}

func logFakeTrackerCall(dir, name, line string) {
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		os.Exit(2)
	}
	_, _ = fmt.Fprintln(f, line)
	_ = f.Close()
}

func fakeIssueResponse(issue fakeHostedIssue, gitlab bool) any {
	if gitlab {
		return map[string]any{"id": issue.ID, "iid": issue.Number, "project_id": 42, "title": issue.Title, "description": issue.Body, "state": issue.Status}
	}
	return issue
}

// fakeComment adds a comment addressed by the Issue's immutable ID.
func fakeComment(dir, file string, issues []fakeHostedIssue, id, body string, gitlab bool) {
	logFakeTrackerCall(dir, "comments", id)
	if os.Getenv("MULIX_TRACKER_WORKFLOW_COMMENT_FAIL") != "" {
		fmt.Fprintln(os.Stderr, "comment failed: fake-sensitive-token")
		os.Exit(1)
	}
	for i, issue := range issues {
		if !gitlab && id != issue.NodeID || gitlab && id != "gid://gitlab/Issue/"+strconv.Itoa(issue.ID) {
			continue
		}
		issues[i].Notes = append(issues[i].Notes, body)
		data, err := json.Marshal(issues)
		if err != nil || os.WriteFile(file, data, 0600) != nil {
			os.Exit(2)
		}
		if gitlab {
			fmt.Print(`{"data":{"createNote":{"note":{"id":"gid://gitlab/Note/1"},"errors":[]}}}`)
		} else {
			fmt.Printf(`{"data":{"addComment":{"subject":{"id":%q}}}}`, id)
		}
		os.Exit(0)
	}
	os.Exit(2)
}

func fakeCloseIssue(dir, file string, issues []fakeHostedIssue, id, reason string, gitlab bool) {
	logFakeTrackerCall(dir, "closes", id)
	if os.Getenv("MULIX_TRACKER_WORKFLOW_CLOSE_FAIL") != "" {
		fmt.Fprintln(os.Stderr, "close failed: fake-sensitive-token")
		os.Exit(1)
	}
	fakeSetIssueState(dir, file, issues, id, "closed", reason, gitlab)
}

func fakeSetIssueState(dir, file string, issues []fakeHostedIssue, id, status, reason string, gitlab bool) {
	shown, operation := "CLOSED", "closeIssue"
	if status == "open" {
		shown, operation = "OPEN", "reopenIssue"
		logFakeTrackerCall(dir, "reopens", id)
	}
	for i, issue := range issues {
		if !gitlab && id != issue.NodeID || gitlab && id != "gid://gitlab/WorkItem/"+strconv.Itoa(issue.ID) {
			continue
		}
		issues[i].Status, issues[i].Reason = status, reason
		data, err := json.Marshal(issues)
		if err != nil || os.WriteFile(file, data, 0600) != nil {
			os.Exit(2)
		}
		if gitlab {
			fmt.Printf(`{"data":{"workItemUpdate":{"workItem":{"id":%q,"iid":%q,"state":%q},"errors":[]}}}`, id, strconv.Itoa(issue.Number), shown)
		} else {
			fmt.Printf(`{"data":{%q:{"issue":{"id":%q,"number":%d,"state":%q}}}}`, operation, id, issue.Number, shown)
		}
		os.Exit(0)
	}
	os.Exit(2)
}

type trackerFixture struct {
	t    *testing.T
	root string
	fake string
	s    flow.State
}

func newTrackerFixture(t *testing.T) trackerFixture {
	t.Helper()
	return newTrackerFixtureFor(t, "github")
}

func newTrackerFixtureFor(t *testing.T, kind string) trackerFixture {
	t.Helper()
	f := fakeTrackerProject(t)
	s := flow.New("delivery", "")
	t.Setenv("MULIX_TRACKER_WORKFLOW_CHANGE", s.Change)
	var err error
	s.Tracker, err = tracker.NewChangeBinding(tracker.Target{Kind: kind, Host: "tracker.example.test", Project: "team/project"})
	if err != nil {
		t.Fatal(err)
	}
	saveStateForTest(t, f.root, s)
	if err := state.SetActive(f.root, s.Change); err != nil {
		t.Fatal(err)
	}
	qualityCLIFile(t, f.root, s.SpecPath, fakeTrackerSpec)
	f.s = s
	return f
}

func fakeTrackerProject(t *testing.T) trackerFixture {
	t.Helper()
	root := chdirTemp(t)
	initMulixRoot(t, root)
	return fakeTrackerForRoot(t, root)
}

func fakeTrackerForRoot(t *testing.T, root string) trackerFixture {
	t.Helper()
	originalPath := os.Getenv("PATH")
	setupFakeGH(t)
	dir := os.Getenv("PATH")
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	qualityCLIFile(t, dir, "glab"+suffix, trackerRead(t, filepath.Join(dir, "gh"+suffix)))
	if err := os.Chmod(filepath.Join(dir, "glab"+suffix), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+originalPath)
	t.Setenv("MULIX_SETUP_TEST_HELPER", "")
	t.Setenv("MULIX_SESSION_ID", "tracker-test")
	fake := t.TempDir()
	qualityCLIFile(t, fake, "issues.json", "[]")
	t.Setenv("MULIX_TRACKER_WORKFLOW_FAKE", fake)
	t.Setenv("MULIX_TRACKER_WORKFLOW_PROJECT", "42")
	t.Setenv("MULIX_TRACKER_WORKFLOW_ROOT", root)
	return trackerFixture{t: t, root: root, fake: fake}
}

func (f trackerFixture) run(args ...string) (string, error) {
	cmd := NewRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(append([]string{"tracker"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func (f trackerFixture) success(args ...string) string {
	f.t.Helper()
	out, err := f.run(args...)
	if err != nil {
		f.t.Fatalf("tracker %v: %v\n%s", args, err, out)
	}
	return out
}

// toTasks moves the change to tasks, where publishing happens.
func (f trackerFixture) toTasks() {
	f.t.Helper()
	s := f.load()
	s.Phase = flow.PhaseTasks
	saveStateForTest(f.t, f.root, s)
}

// publish has the human confirm the spec and cards, then publishes them.
func (f trackerFixture) publish() string {
	f.t.Helper()
	qualityCommand(f.t, "approve")
	return f.success("publish")
}

// publishTwoTasks publishes the fixture's spec as Issue 10 and its two tasks
// as 11 and 12, and leaves the change in tasks.
func (f trackerFixture) publishTwoTasks() {
	f.t.Helper()
	f.writeTwoTasks()
	f.toTasks()
	f.publish()
}

var trackerTestToken = regexp.MustCompile(`(?m)^Token: ([a-f0-9]{64})$`)

func (f trackerFixture) token(args ...string) string {
	f.t.Helper()
	out := f.success(args...)
	m := trackerTestToken.FindStringSubmatch(out)
	if m == nil {
		f.t.Fatalf("tracker %v did not show an approval token:\n%s", args, out)
	}
	return m[1]
}

func trackerRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (f trackerFixture) posts() int {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.fake, "posts"))
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	return bytes.Count(data, []byte("POST\n"))
}

// specSnapshot is the local spec file for a remote spec Issue body: the Issue
// title as its H1, then the body below the marker.
func specSnapshot(body string) string {
	_, draft, _ := strings.Cut(body, "\n\n")
	return "# Spec: value returns two\n\n" + draft
}

func (f trackerFixture) remote() []fakeHostedIssue {
	f.t.Helper()
	var issues []fakeHostedIssue
	if err := json.Unmarshal([]byte(trackerRead(f.t, filepath.Join(f.fake, "issues.json"))), &issues); err != nil {
		f.t.Fatal(err)
	}
	return issues
}

func (f trackerFixture) setRemote(issues []fakeHostedIssue) {
	f.t.Helper()
	b, err := json.Marshal(issues)
	if err != nil {
		f.t.Fatal(err)
	}
	qualityCLIFile(f.t, f.fake, "issues.json", string(b))
}

// Publishing writes the spec and every card exactly as the human confirmed
// them, blockers before the tasks they block (AC-006, AC-008).
func TestPublishWritesExactlyTheConfirmedDelivery(t *testing.T) {
	f := newTrackerFixture(t)
	if out, err := f.run("publish"); err == nil || !strings.Contains(err.Error(), "published from tasks") {
		t.Fatalf("published before the change had tasks: %v\n%s", err, out)
	}
	f.writeTwoTasks()
	first, second := f.s.TasksDir+"/01-value.md", f.s.TasksDir+"/02-existing.md"
	card := strings.Replace(issueTaskText(1, "Implement Value", "code", "TestValue"), quality.NoBlockers, "- "+issueTaskTitle("Check Existing"), 1)
	qualityCLIFile(t, f.root, first, card)
	f.toTasks()
	refused := func(want string) {
		t.Helper()
		before := f.stateBytes()
		out, err := f.run("publish")
		if err == nil || !strings.Contains(err.Error(), want) || f.posts() != 0 || f.stateBytes() != before {
			t.Fatalf("want a refusal naming %q before anything is written: %v, %d POSTs\n%s", want, err, f.posts(), out)
		}
	}
	refused("the human has not confirmed this delivery")

	// The preview needs no confirmation and writes nothing.
	before := f.stateBytes()
	preview := f.success("publish", "--dry-run")
	for _, want := range []string{"tracker.example.test", "team/project", "Title: Spec: value returns two\n", "Labels: ready-for-agent\n", "(US 1) Value returns exactly two.", "Not publishable yet: the human has not confirmed this delivery"} {
		if !strings.Contains(preview, want) {
			t.Fatalf("the preview lacks %q:\n%s", want, preview)
		}
	}
	if spec, two, one := strings.Index(preview, "Create spec"), strings.Index(preview, "Create task-2"), strings.Index(preview, "Create task-1"); spec < 0 || two < spec || one < two {
		t.Fatalf("the preview does not list Task 2 before Task 1, which it blocks:\n%s", preview)
	}
	if strings.Contains(preview, "Token:") || f.posts() != 0 || f.stateBytes() != before {
		t.Fatalf("the preview wrote something or asks for a token:\n%s", preview)
	}

	out := qualityCommand(t, "approve")
	if !strings.Contains(out, "Task 1: value: Implement Value, blocked by Task 2\n") || !strings.Contains(out, "next: mulix tracker publish") {
		t.Fatalf("approve should repeat what was confirmed and what follows:\n%s", out)
	}
	for _, rel := range []string{f.s.SpecPath, second} {
		text := trackerRead(t, filepath.Join(f.root, rel))
		qualityCLIFile(t, f.root, rel, text+"\n")
		refused("changed since the human confirmed this delivery: " + rel)
		qualityCLIFile(t, f.root, rel, text)
	}
	f.success("publish")

	b := f.load().Tracker
	parent := "\n\n## Parent\n\nSpec: value returns two #10\n\n"
	body := func(text string) string {
		_, rest, _ := strings.Cut(text, "\n\n")
		return rest
	}
	want := []fakeHostedIssue{
		{Title: "Spec: value returns two", Body: b.Marker(0) + "\n\n" + fakeTrackerSpecBody},
		{Title: "value: Check Existing", Body: b.Marker(2) + parent + body(issueTaskText(2, "Check Existing", "verification", "TestExisting"))},
		{Title: "value: Implement Value", Body: b.Marker(1) + parent + body(card)},
	}
	got := f.remote()
	if len(got) != len(want) {
		t.Fatalf("published %d Issues, want %d", len(got), len(want))
	}
	for i, issue := range got {
		if issue.Title != want[i].Title || issue.Body != want[i].Body || strings.Join(issue.Labels, ",") != tracker.ReadyLabel {
			t.Errorf("Issue %d is not the confirmed text:\n%+v\nwant %+v", issue.Number, issue, want[i])
		}
	}
	if b.Issues[0].Title != "Spec: value returns two" {
		t.Errorf("publication did not accept the confirmed title: %+v", b.Issues[0])
	}
	posts := f.posts()
	if out := f.success("publish"); !strings.Contains(out, "Nothing to publish") || f.posts() != posts {
		t.Fatalf("publishing again should write nothing:\n%s", out)
	}
	qualityCommand(t, "state", "transition", "tasks-complete")
}

// ADR 0009: Issues are created ready for an agent, and mulix never creates
// the label implicitly. GitLab would make it on first use, so both stop at
// the dry run, before any intent is recorded.
func TestPublishRequiresTheReadyLabel(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			f := newTrackerFixtureFor(t, kind)
			f.writeTwoTasks()
			f.toTasks()
			qualityCommand(t, "approve")
			before := trackerRead(t, state.PathFor(f.root, f.s.Change))
			t.Setenv("MULIX_TRACKER_WORKFLOW_NO_LABEL", "1")
			for _, args := range [][]string{{"publish", "--dry-run"}, {"publish"}} {
				if out, err := f.run(args...); err == nil || !strings.Contains(err.Error(), `no "ready-for-agent" label`) || !strings.Contains(err.Error(), "setup-mulix") {
					t.Fatalf("%v passed in a project without the label: %v\n%s", args, err, out)
				}
			}
			if f.posts() != 0 || trackerRead(t, state.PathFor(f.root, f.s.Change)) != before {
				t.Fatal("a refused plan wrote something")
			}
			t.Setenv("MULIX_TRACKER_WORKFLOW_NO_LABEL", "")
			f.success("publish")
			if got := f.remote(); len(got) != 3 || strings.Join(got[0].Labels, ",") != tracker.ReadyLabel {
				t.Fatalf("the spec Issue was not created ready for an agent: %+v", got)
			}
		})
	}
}

// A creation whose answer was lost is reconciled by running publish again: it
// adopts only the Issue whose text the human confirmed, never posts it twice,
// and then goes on with the rest.
func TestPublishRecoversCreatedIssueWithoutDuplicate(t *testing.T) {
	f := newTrackerFixture(t)
	f.writeTwoTasks()
	f.toTasks()
	qualityCommand(t, "approve")
	t.Setenv("MULIX_TRACKER_WORKFLOW_LOST_NUMBER", "10")
	if out, err := f.run("publish"); err == nil || strings.Contains(fmt.Sprint(err)+out, "fake-sensitive-token") || !strings.Contains(err.Error(), "run mulix tracker publish again") {
		t.Fatalf("expected a sanitized interrupted-create error: %v %q", err, out)
	}
	t.Setenv("MULIX_TRACKER_WORKFLOW_LOST_NUMBER", "")
	got := f.remote()
	if len(got) != 1 || f.posts() != 1 {
		t.Fatalf("fake server did not accept exactly one create: %+v, POSTs: %d", got, f.posts())
	}
	if pinned := f.load(); pinned.Tracker.Target.ProjectID != "42" {
		t.Fatalf("project ID was not persisted on interruption: %+v", pinned.Tracker)
	}
	if _, err := f.run("preview", "spec"); err == nil {
		t.Fatal("an uncertain publication was exposed as bound")
	}
	before := f.stateBytes()
	duplicate := got[0]
	duplicate.ID, duplicate.Number = 999, 99
	wrongBody := got[0]
	wrongBody.Body += "\nAn unapproved change.\n"
	wrongRepo := got[0]
	wrongRepo.Repo = "https://tracker.example.test/api/v3/repos/team/other"
	for _, tc := range []struct {
		name string
		list []fakeHostedIssue
	}{
		{"zero matches", []fakeHostedIssue{}},
		{"multiple matches", []fakeHostedIssue{got[0], duplicate}},
		{"changed body", []fakeHostedIssue{wrongBody}},
		{"wrong project", []fakeHostedIssue{wrongRepo}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.setRemote(tc.list)
			if _, err := f.run("publish", "--dry-run"); err == nil {
				t.Fatal("preview offered unsafe recovery")
			}
			if _, err := f.run("publish"); err == nil || f.posts() != 1 || f.stateBytes() != before {
				t.Fatalf("unsafe retry changed state or posted: %v, POSTs: %d", err, f.posts())
			}
		})
	}
	// A retitle before recovery is not adopted as the confirmed title, and a
	// local edit after the first POST needs its own confirmation.
	got[0].Title = "Retitled before recovery"
	f.setRemote(got)
	edited := fakeTrackerSpec + "Local edit made after the first POST.\n"
	qualityCLIFile(t, f.root, f.s.SpecPath, edited)
	if out := f.success("publish", "--dry-run"); !strings.Contains(out, "Recover spec as Issue #10 (no POST)") {
		t.Fatalf("the preview should show the recovery:\n%s", out)
	}
	if out, err := f.run("publish"); err == nil || !strings.Contains(err.Error(), "changed since the human confirmed") || !strings.Contains(out, "Bound spec to Issue #10") {
		t.Fatalf("the spec should be bound and the edit refused: %v\n%s", err, out)
	}
	if f.posts() != 1 || trackerRead(t, filepath.Join(f.root, f.s.SpecPath)) != edited {
		t.Fatal("recovery attempted a second POST or replaced the draft")
	}
	if title := f.load().Tracker.Issues[0].Title; title != "Spec: value returns two" {
		t.Fatalf("recovery accepted the remote title %q instead of the approved one", title)
	}
	out := f.success("preview", "spec")
	if !strings.Contains(out, "#10") || !strings.Contains(out, "Local edit made after the first POST.") || !strings.Contains(out, "Remote title changed from") {
		t.Fatalf("recovered Issue, edited draft or retitle missing from preview:\n%s", out)
	}
	qualityCLIFile(t, f.root, f.s.SpecPath, fakeTrackerSpec)
	got[0].Title = "Spec: value returns two"
	f.setRemote(got)
	f.success("publish")
	if len(f.remote()) != 3 || f.posts() != 3 {
		t.Fatalf("the rest of the plan was not published once: %d Issues, %d POSTs", len(f.remote()), f.posts())
	}
}

func TestPublishCheckpointFailureStopsBeforeMutation(t *testing.T) {
	f := newTrackerFixture(t)
	f.writeTwoTasks()
	f.toTasks()
	qualityCommand(t, "approve")
	ctx := context.Background()
	failure := errors.New("checkpoint rename is visible but durable commit failed")
	err := lockfile.With(ctx, f.root, lockfile.ChangeKey(f.s.Change), func() error {
		return publishDelivery(ctx, io.Discard, f.root, f.load(), func(root string, s flow.State) error {
			if err := state.Save(root, s); err != nil {
				return err
			}
			return failure
		})
	})
	if !errors.Is(err, failure) || f.posts() != 0 || len(f.remote()) != 0 {
		t.Fatalf("durability failure did not stop at the provider mutation boundary: %v, POSTs: %d", err, f.posts())
	}
}

// A listing can lag the create it follows. The positive receipt names the
// Issue, so publication binds it at once with a single create request each.
func TestPublishBindsCreatedIssueWhileListingLags(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			f := newTrackerFixtureFor(t, kind)
			t.Setenv("MULIX_TRACKER_WORKFLOW_LIST_LAG", "10")
			f.publishTwoTasks()
			if f.posts() != 3 {
				t.Fatalf("publication made %d create requests", f.posts())
			}
			s, err := state.Load(f.root, f.s.Change)
			if err != nil {
				t.Fatal(err)
			}
			if m := s.Tracker.Issues[0]; !m.Published() || m.Number != "10" {
				t.Fatalf("created Issue was not bound: %+v", m)
			}
		})
	}
}

func TestPublishPositiveReceiptRejectsSubstituteOnRetry(t *testing.T) {
	f := newTrackerFixture(t)
	f.writeTwoTasks()
	f.toTasks()
	qualityCommand(t, "approve")
	// POST positively returns #10, then both listing and GET expose #11 with
	// identical body and marker. Neither this invocation nor another
	// may change the observed receipt's identity to #11.
	t.Setenv("MULIX_TRACKER_WORKFLOW_REPLACE_RECEIPT", "10")
	if _, err := f.run("publish"); err == nil || f.posts() != 1 {
		t.Fatalf("conflicting creation did not stop with a single provider mutation: %v", err)
	}
	for _, args := range [][]string{{"publish", "--dry-run"}, {"publish"}} {
		if out, err := f.run(args...); err == nil {
			t.Fatalf("%v would adopt the substitute for the observed receipt:\n%s", args, out)
		}
	}
	if f.posts() != 1 {
		t.Fatalf("recovery attempted another mutation: %d", f.posts())
	}
	pending, err := state.Load(f.root, f.s.Change)
	if err != nil {
		t.Fatal(err)
	}
	m := pending.Tracker.Issues[0]
	if m.Published() || m.Receipt == nil || m.Receipt.Number != "10" || m.Receipt.NodeID != "I_fake_10" {
		t.Fatalf("observed identity was not retained in pending state: %+v", m)
	}
	m.Receipt = nil
	pending.Tracker.Issues[0] = m
	if err := state.Save(f.root, pending); err == nil {
		t.Fatal("ordinary save cleared the observed receipt")
	}
	remote := f.remote()
	remote[0].ID, remote[0].Number, remote[0].NodeID = 910, 10, "I_fake_10"
	f.setRemote(remote)
	t.Setenv("MULIX_TRACKER_WORKFLOW_REPLACE_RECEIPT", "")
	f.success("publish")
	if f.posts() != 3 {
		t.Fatal("recovering the original receipt issued another mutation")
	}
}

func TestApplyRejectsStaleApprovalAndLocalEdits(t *testing.T) {
	f := newTrackerFixture(t)
	f.publishTwoTasks()
	remote := f.remote()
	remote[0].Body += "Remote edit.\n"
	f.setRemote(remote)
	before := trackerRead(t, state.PathFor(f.root, f.s.Change))
	file := filepath.Join(f.root, f.s.SpecPath)
	// Proof that even missing lock bookkeeping is not created by preview.
	if err := os.RemoveAll(filepath.Join(f.root, layout.LocksDir)); err != nil {
		t.Fatal(err)
	}
	old := f.token("preview", "spec")
	if _, err := os.Lstat(filepath.Join(f.root, layout.LocksDir)); !os.IsNotExist(err) {
		t.Fatalf("preview created local lock files: %v", err)
	}
	remote[0].Body += "A concurrent remote edit.\n"
	f.setRemote(remote)
	if _, err := f.run("apply", "spec", "--expect", old); err == nil || trackerRead(t, file) != fakeTrackerSpec {
		t.Fatalf("stale remote approval overwrote snapshot: %v", err)
	}
	old = f.token("preview", "spec")
	local := strings.ReplaceAll(fakeTrackerSpec, "\n", "\r\n") + "Keep this local work.\r\n"
	qualityCLIFile(t, f.root, f.s.SpecPath, local)
	if _, err := f.run("apply", "spec", "--expect", old); err == nil {
		t.Fatal("approval was reused after a local edit")
	}
	defaultToken := f.token("preview", "spec")
	if _, err := f.run("apply", "spec", "--expect", defaultToken); err == nil {
		t.Fatal("an approved default apply overwrote local work")
	}
	if _, err := f.run("apply", "spec", "--backup-local", "--expect", defaultToken); err == nil {
		t.Fatal("an approval without the backup choice was accepted for replacement")
	}
	if trackerRead(t, file) != local || trackerRead(t, state.PathFor(f.root, f.s.Change)) != before {
		t.Fatal("a rejected apply modified the snapshot or binding")
	}
	f.success("apply", "spec", "--backup-local", "--expect", f.token("preview", "spec", "--backup-local"))
	entries, err := filepath.Glob(filepath.Join(f.root, layout.ChangeRuntimeDir(f.s.Change), "tracker-backups", "*.md"))
	if err != nil || len(entries) != 1 || trackerRead(t, entries[0]) != local || trackerRead(t, file) != specSnapshot(remote[0].Body) || f.posts() != 3 {
		t.Fatalf("confirmed apply failed to back up exact local bytes and install only the approved remote body: %v (%v)", entries, err)
	}
}

func TestApplyKeepsApprovedBytesDespiteOpenEditor(t *testing.T) {
	f := newTrackerFixture(t)
	f.publishTwoTasks()
	remote := f.remote()
	remote[0].Body += "Remote amendment.\n"
	f.setRemote(remote)
	local := strings.ReplaceAll(fakeTrackerSpec, "\n", "\r\n") + "Keep the exact approved bytes.\r\n"
	qualityCLIFile(t, f.root, f.s.SpecPath, local)
	path := filepath.Join(f.root, f.s.SpecPath)
	statePath := state.PathFor(f.root, f.s.Change)
	before := trackerRead(t, statePath)
	token := f.token("preview", "spec", "--backup-local")

	// Simulate an editor that opened the original file and saved through that
	// FD after apply displaced the path. No sleeps or competing goroutines.
	editor, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer editor.Close()
	out, err := f.run("apply", "spec", "--backup-local", "--expect", token)
	if err != nil {
		var renameErr *os.LinkError
		if runtime.GOOS == "windows" && errors.As(err, &renameErr) && renameErr.Op == "rename" && strings.Contains(err.Error(), "could not displace local file") {
			if trackerRead(t, path) != local || trackerRead(t, statePath) != before {
				t.Fatalf("sharing failure changed the active file or state: %v", err)
			}
			t.Logf("Windows refused to rename an open file and apply failed safely: %v", err)
			return
		}
		t.Fatalf("apply: %v\n%s", err, out)
	}
	const edited = "Editor replaced all bytes through the retained inode.\n"
	if err := editor.Truncate(0); err != nil {
		t.Fatal(err)
	}
	if _, err := editor.WriteAt([]byte(edited), 0); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(f.root, layout.ChangeRuntimeDir(f.s.Change), "tracker-backups")
	approved, err := filepath.Glob(filepath.Join(base, "spec-approved-*", "local.md"))
	if err != nil || len(approved) != 1 || trackerRead(t, approved[0]) != local {
		t.Fatalf("open editor save lost the independent exact approved backup: %v, %v\n%s", approved, err, out)
	}
	editing, err := filepath.Glob(filepath.Join(base, "spec-*.md"))
	if err != nil || len(editing) != 1 || trackerRead(t, editing[0]) != edited || trackerRead(t, path) != specSnapshot(remote[0].Body) {
		t.Fatalf("editor's own save or the installed snapshot was lost: %v, %v\n%s", editing, err, out)
	}
	if !strings.Contains(out, "exact approved backup") || !strings.Contains(out, "displaced editing file") {
		t.Fatalf("apply did not distinguish the two paths:\n%s", out)
	}
}

func TestApplyPreservesConcurrentEditorSave(t *testing.T) {
	for _, tc := range []struct {
		name       string
		beforeMove bool
	}{
		{"autosave before displacement", true},
		{"editor recreates the path after displacement", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTrackerFixture(t)
			f.publishTwoTasks()
			remote := f.remote()
			remote[0].Body += "Remote amendment.\n"
			f.setRemote(remote)
			local := fakeTrackerSpec + "Previously approved for backup.\n"
			edited := local + "New bytes from the editor.\r\n"
			qualityCLIFile(t, f.root, f.s.SpecPath, local)
			path := filepath.Join(f.root, f.s.SpecPath)
			statePath := state.PathFor(f.root, f.s.Change)
			before := trackerRead(t, statePath)
			ctx := context.Background()
			var out bytes.Buffer
			err := lockfile.With(ctx, f.root, lockfile.ChangeKey(f.s.Change), func() error {
				s, err := state.Load(f.root, f.s.Change)
				if err != nil {
					return err
				}
				v, err := readSnapshotView(ctx, f.root, s, 0, true)
				if err != nil {
					return err
				}
				return v.apply(&out, f.root, s, func(from, to string) error {
					if tc.beforeMove {
						qualityCLIFile(t, f.root, f.s.SpecPath, edited)
					}
					if err := os.Rename(from, to); err != nil {
						return err
					}
					if !tc.beforeMove {
						qualityCLIFile(t, f.root, f.s.SpecPath, edited)
					}
					return nil
				})
			})
			if err == nil || trackerRead(t, path) != edited || trackerRead(t, statePath) != before {
				t.Fatalf("autosave overwritten or stale snapshot accepted: local=%q err=%v output=%s", trackerRead(t, path), err, &out)
			}
			backups, err := filepath.Glob(filepath.Join(f.root, layout.ChangeRuntimeDir(f.s.Change), "tracker-backups", "*.md"))
			want := local
			if tc.beforeMove {
				want = edited
			}
			if err != nil || len(backups) != 1 || trackerRead(t, backups[0]) != want {
				t.Fatalf("the displaced editor bytes were not preserved: %v %v", backups, err)
			}
		})
	}
}

// ADR 0009: the snapshot is the Issue's title and body. Its state, labels
// and comments are tracker metadata; a retitle is drift like a body edit.
func TestIssueSnapshotIsTitleAndBodyNotMetadata(t *testing.T) {
	f := newTrackerFixture(t)
	f.publishTwoTasks()
	token := f.token("preview", "spec")
	before := trackerRead(t, state.PathFor(f.root, f.s.Change))
	remote := f.remote()
	remote[0].Status, remote[0].Labels, remote[0].Replies = "closed", []string{"ready"}, 8
	remote[0].Body = strings.ReplaceAll(remote[0].Body, "\n", "\r\n")
	f.setRemote(remote)
	f.success("apply", "spec", "--expect", token)
	if trackerRead(t, state.PathFor(f.root, f.s.Change)) != before || trackerRead(t, filepath.Join(f.root, f.s.SpecPath)) != fakeTrackerSpec {
		t.Fatal("metadata-only change rewrote the binding or snapshot")
	}
	if _, err := checkTrackerSync(t.Context(), f.root, f.load(), flow.EventTasksComplete); err != nil {
		t.Fatalf("metadata-only change was reported as drift: %v", err)
	}

	remote[0].Title = "Spec: value returns three"
	f.setRemote(remote)
	if _, err := checkTrackerSync(t.Context(), f.root, f.load(), flow.EventTasksComplete); err == nil || !strings.Contains(err.Error(), "title or body has drifted") {
		t.Fatalf("a remote retitle must block the next transition: %v", err)
	}
	if _, err := f.run("apply", "spec", "--expect", token); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("an approval from before the retitle applied it: %v", err)
	}
	preview := f.success("preview", "spec")
	if !strings.Contains(preview, "Remote title changed from") || !strings.Contains(preview, "  Spec: value returns two\n") || !strings.Contains(preview, "  # Spec: value returns three\n") {
		t.Fatalf("preview should show the remote title as the H1 it will write:\n%s", preview)
	}
	f.success("apply", "spec", "--expect", trackerTestToken.FindStringSubmatch(preview)[1])
	if got := trackerRead(t, filepath.Join(f.root, f.s.SpecPath)); tracker.NormalizeBody(got) != strings.Replace(fakeTrackerSpec, "returns two", "returns three", 1) {
		t.Fatalf("apply did not write the remote title to the local H1:\n%q", got)
	}
	if s := f.load(); s.Tracker.Issues[0].Title != "Spec: value returns three" {
		t.Fatalf("apply did not accept the remote title: %+v", s.Tracker.Issues[0])
	}
	if _, err := checkTrackerSync(t.Context(), f.root, f.load(), flow.EventTasksComplete); err != nil {
		t.Fatalf("a synchronized retitle still reads as drift: %v", err)
	}
	remote = f.remote()
	remote[0].ID++ // same number, marker and contents, but a different Issue
	f.setRemote(remote)
	if _, err := f.run("preview", "spec"); err == nil {
		t.Fatal("accepted a different Issue ID at the bound number")
	}
}

func TestPublishTasksResumesPartialBatch(t *testing.T) {
	f := newTrackerFixture(t)
	f.toTasks()
	s := f.load()
	qualityCLIFile(t, f.root, quality.PolicyPath, issueTaskPolicy)
	for n := 1; n <= 3; n++ {
		body := issueTaskText(n, fmt.Sprintf("definition %d", n), "code", fmt.Sprintf("TestTask%d", n))
		body = strings.Replace(body, "## Acceptance criteria", "Dependencies: follow the previous task.\n\n## Acceptance criteria", 1)
		qualityCLIFile(t, f.root, fmt.Sprintf("%s/%02d-definition.md", s.TasksDir, n), body)
	}
	qualityCommand(t, "approve")
	oldPath := filepath.Join(f.root, s.TasksDir, "03-definition.md")
	newPath := filepath.Join(f.root, s.TasksDir, "03-renamed.md")
	if err := os.Rename(oldPath, newPath); err != nil {
		t.Fatal(err)
	}
	if _, err := f.run("publish"); err == nil || f.posts() != 0 {
		t.Fatalf("renamed task plan authorized a POST: %v, POSTs: %d", err, f.posts())
	}
	if err := os.Rename(newPath, oldPath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MULIX_TRACKER_WORKFLOW_LOST_NUMBER", "12")
	if _, err := f.run("publish"); err == nil || f.posts() != 3 {
		t.Fatalf("did not stop after an interrupted second task: %v, POSTs: %d", err, f.posts())
	}
	f.success("preview", "task-1")
	t.Setenv("MULIX_TRACKER_WORKFLOW_LOST_NUMBER", "")
	f.success("publish")
	f.success("preview", "task-2")
	remote := f.remote()
	if f.posts() != 4 || len(remote) != 4 || !strings.Contains(remote[3].Body, "\n\n## Parent\n\nSpec: value returns two #10\n\n## What to build\n") || !strings.Contains(remote[3].Body, "Dependencies: follow the previous task.") || remote[3].Title != "value: definition 3" || strings.Contains(remote[3].Body, "# value:") {
		t.Fatalf("task did not preserve the full definition and verified parent spec link: %+v", remote)
	}

	// Applying a task snapshot changes exactly that task, not its spec.
	task := filepath.Join(f.root, s.TasksDir, "03-definition.md")
	remote[3].Body = addTaskNote(remote[3].Body, "Approved task amendment.")
	f.setRemote(remote)
	f.success("apply", "task-3", "--expect", f.token("preview", "task-3"))
	if _, draft, _ := strings.Cut(remote[3].Body, "\n## What to build"); trackerRead(t, task) != "# value: definition 3\n\n## What to build"+draft || trackerRead(t, filepath.Join(f.root, s.SpecPath)) != fakeTrackerSpec || f.posts() != 4 {
		t.Fatal("task apply wrote outside the bound snapshot")
	}

	// A changed slot path must not redirect apply, even with valid Markdown at
	// that path. Simulate an edited state file (not a supported setter).
	approval := f.token("preview", "task-3")
	other := ".mulix/.runtime/another/issues/03-definition.md"
	qualityCLIFile(t, f.root, other, "Do not touch this change.\n")
	p := state.PathFor(f.root, f.s.Change)
	metadata := trackerRead(t, p)
	body := trackerRead(t, task)
	if !strings.Contains(metadata, s.TasksDir+"/03-definition.md") {
		t.Fatal("task slot did not persist a root-relative path")
	}
	qualityCLIFile(t, f.root, filepath.ToSlash(layout.ChangeRuntimePath(f.s.Change, layout.StateFile)), strings.ReplaceAll(metadata, s.TasksDir+"/03-definition.md", other))
	if _, err := f.run("apply", "task-3", "--expect", approval); err == nil || trackerRead(t, filepath.Join(f.root, other)) != "Do not touch this change.\n" || trackerRead(t, task) != body {
		t.Fatalf("apply accepted a borrowed task path: %v", err)
	}
}

func TestApplyRecoversMetadataForIdenticalSnapshot(t *testing.T) {
	f := newTrackerFixture(t)
	f.publishTwoTasks()
	remote := f.remote()
	remote[0].Body += "Remote amendment.\n"
	f.setRemote(remote)
	old := f.token("preview", "spec")
	// Simulate interruption after writing the snapshot, but before saving the
	// new baseline. The matching file is enough only with a fresh approval.
	qualityCLIFile(t, f.root, f.s.SpecPath, specSnapshot(remote[0].Body))
	if _, err := f.run("apply", "spec", "--expect", old); err == nil {
		t.Fatal("pre-write approval was reused for metadata recovery")
	}
	before := trackerRead(t, state.PathFor(f.root, f.s.Change))
	f.success("apply", "spec", "--expect", f.token("preview", "spec"))
	if got := trackerRead(t, state.PathFor(f.root, f.s.Change)); got == before || f.posts() != 3 {
		t.Fatal("metadata was not recovered without another remote write")
	}
}
