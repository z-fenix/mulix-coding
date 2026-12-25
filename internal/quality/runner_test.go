package quality

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestQualityProcess(t *testing.T) {
	if os.Getenv("MULIX_QUALITY_PROCESS") != "1" {
		return
	}
	if i := slices.Index(os.Args, "--"); i > 0 && i+1 < len(os.Args) && os.Args[i+1] == "enter" {
		os.Exit(enterProcess(os.Args[i+2:]))
	}
	mode := os.Args[len(os.Args)-1]
	event := func(status string) { fmt.Printf("{\"name\":\"fixture#TestValue\",\"status\":%q}\n", status) }
	switch mode {
	case "overflow-stdout", "overflow-stderr":
		failure := []byte("{\"name\":\"fixture#TestValue\",\"status\":\"fail\"}\n")
		_, _ = os.Stdout.Write(failure)
		stream, paddingSize := os.Stdout, outputLimit-len(failure)
		if mode == "overflow-stderr" {
			stream, paddingSize = os.Stderr, outputLimit
		}
		padding := bytes.Repeat([]byte{'\n'}, paddingSize)
		for len(padding) > 0 {
			n := min(len(padding), 8192)
			_, _ = stream.Write(padding[:n])
			padding = padding[n:]
		}
		_, _ = stream.Write([]byte("invalid output beyond capture limit\n"))
		os.Exit(1)
	case "value":
		data, _ := os.ReadFile("value.go")
		if strings.Contains(string(data), "implemented") {
			event("pass")
		} else {
			event("fail")
			os.Exit(1)
		}
	case "hold":
		time.Sleep(5 * time.Second)
		os.Exit(0)
	case "pass":
		event("pass")
	case "counted-pass":
		// Count each execution outside the project, whose files a run
		// fingerprints.
		f, err := os.OpenFile(os.Getenv("MULIX_QUALITY_COUNT_OUT"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err == nil {
			_, _ = f.WriteString("ran\n")
			_ = f.Close()
		}
		event("pass")
	case "flaky":
		// Fails the first time, passes once its marker exists.
		marker := os.Getenv("MULIX_QUALITY_FLAKY")
		if _, err := os.Stat(marker); err != nil {
			_ = os.WriteFile(marker, []byte("seen\n"), 0600)
			event("fail")
			os.Exit(1)
		}
		event("pass")
	case "env":
		// Record the named tests outside the project, whose files a run
		// fingerprints, then report one test more than any run names.
		named, set := os.LookupEnv(TestsEnv)
		pwd := runtime.GOOS == "windows" // Windows does not use PWD
		if here, err := os.Stat("."); err == nil {
			there, err := os.Stat(os.Getenv("PWD"))
			pwd = pwd || err == nil && os.SameFile(here, there)
		}
		_ = os.WriteFile(os.Getenv("MULIX_QUALITY_ENV_OUT"), fmt.Appendf(nil, "pwd=%v\n%v\n%s", pwd, set, named), 0600)
		for _, name := range []string{"fixture#TestValue", "fixture#TestZero", "fixture#TestOther"} {
			fmt.Printf("{\"name\":%q,\"status\":\"pass\"}\n", name)
		}
	case "print":
		// Print what the test prepared for the suite, whose ID precedes the
		// mode, and keep the variables the suite received.
		suite, dir := os.Args[len(os.Args)-2], os.Getenv("MULIX_QUALITY_PRINT")
		tests, setTests := os.LookupEnv(TestsEnv)
		include, setInclude := os.LookupEnv(IncludeTestsEnv)
		_ = os.WriteFile(filepath.Join(dir, suite+".env"), fmt.Appendf(nil, "tests=%v %s\ninclude=%v %s", setTests, tests, setInclude, include), 0600)
		out, err := os.ReadFile(filepath.Join(dir, suite+".out"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		_, _ = os.Stdout.Write(out)
		if os.Getenv("MULIX_QUALITY_PRINT_EXIT") == suite {
			os.Exit(3)
		}
	case "files", "files-list", "files-ready":
		os.Exit(filesProcess(os.Args[len(os.Args)-2], mode))
	case "touch":
		if err := os.MkdirAll(filepath.Dir(os.Getenv("MULIX_QUALITY_TOUCH")), 0755); err != nil {
			os.Exit(2)
		}
		if err := os.WriteFile(os.Getenv("MULIX_QUALITY_TOUCH"), nil, 0600); err != nil {
			os.Exit(2)
		}
	case "trees":
		// Act as the suite whose ID precedes the mode: print what the test
		// prepared for it in the base checkout or in the change, and log the
		// variables it received there. Executions are divided by "---"; the
		// last one repeats. A leading "exit N" line sets the exit code, which
		// otherwise follows the results.
		suite, dir, tree := os.Args[len(os.Args)-2], os.Getenv("MULIX_QUALITY_PRINT"), "change"
		here, _ := os.Stat(".")
		if base, err := os.Stat(os.Getenv("MULIX_QUALITY_CHECKOUT")); err == nil && os.SameFile(here, base) {
			tree = "base"
		}
		if merged, err := os.Stat(os.Getenv("MULIX_QUALITY_MERGED")); err == nil && os.SameFile(here, merged) {
			tree = "merged"
		}
		if f, err := os.OpenFile(filepath.Join(dir, suite+"."+tree+".env"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
			if suite == RegressionSuiteID {
				_, listed := os.LookupEnv(TestsEnv)
				fmt.Fprintf(f, "tests=%q listed=%v\n", os.Getenv(TestsEnv), listed)
			} else {
				fmt.Fprintf(f, "tests=%q waived=%q\n", os.Getenv(TestsEnv), os.Getenv(WaivedTestsEnv))
			}
			_ = f.Close()
		}
		// The order in which the suites start and end; one that the test names
		// in MULIX_QUALITY_MEET ends only once all of those have started.
		order := func(mark string) {
			if f, err := os.OpenFile(filepath.Join(dir, "order"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
				_, _ = f.WriteString(mark + suite + " ")
				_ = f.Close()
			}
		}
		order("+")
		if meet := strings.Fields(os.Getenv("MULIX_QUALITY_MEET")); slices.Contains(meet, suite) {
			met := func() bool {
				seen, _ := os.ReadFile(filepath.Join(dir, "order"))
				return !slices.ContainsFunc(meet, func(id string) bool { return !strings.Contains(string(seen), "+"+id+" ") })
			}
			for limit := time.Now().Add(15 * time.Second); !met(); time.Sleep(10 * time.Millisecond) {
				if time.Now().After(limit) {
					fmt.Fprintln(os.Stderr, "the other suites never started")
					os.Exit(2)
				}
			}
		}
		file := filepath.Join(dir, suite+"."+tree)
		data, err := os.ReadFile(file)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		out, rest, more := strings.Cut(string(data), "---\n")
		if more {
			_ = os.WriteFile(file, []byte(rest), 0600)
		}
		code := 0
		if strings.Contains(out, `"fail"`) {
			code = 1
		}
		if line, after, ok := strings.Cut(out, "\n"); ok && strings.HasPrefix(line, "exit ") {
			code, _ = strconv.Atoi(line[5:])
			out = after
		}
		if os.Remove(filepath.Join(dir, suite+".held")) == nil {
			// Something the suite started goes on with its output.
			cmd := exec.Command(os.Args[0], "-test.run=^TestQualityProcess$", "--", "hold")
			cmd.Dir, cmd.Stdout = os.TempDir(), os.Stdout
			_ = cmd.Start()
		}
		if litter := os.Getenv("MULIX_QUALITY_LITTER"); litter != "" {
			_ = os.WriteFile(litter, []byte("left by the suite\n"), 0600)
		}
		fmt.Print(out)
		order("-")
		os.Exit(code)
	case "run-id":
		if f, err := os.OpenFile(os.Getenv("MULIX_QUALITY_ENV_OUT"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
			fmt.Fprintln(f, os.Getenv(RunIDEnv))
			_ = f.Close()
		}
	case "list", "shard":
		os.Exit(shardedProcess(os.Args[len(os.Args)-2], mode))
	case "fail":
		event("fail")
		os.Exit(1)
	case "false-pass":
		event("pass")
		fmt.Fprintln(os.Stderr, "PASS")
		os.Exit(1)
	case "empty":
	case "skip":
		event("skip")
	case "missing":
		fmt.Println(`{"name":"fixture#TestOther","status":"pass"}`)
	case "malformed":
		fmt.Println("PASS")
	case "duplicate":
		event("pass")
		event("pass")
	case "mutate":
		_ = os.WriteFile("value.go", []byte("changed by command"), 0600)
		event("pass")
	case "sleep":
		time.Sleep(10 * time.Second)
	case "pass-then-sleep", "fail-then-sleep":
		event(strings.TrimSuffix(mode, "-then-sleep"))
		fmt.Print(`{"name":"fixture#TestCut","sta`)
		time.Sleep(10 * time.Second)
	case "slow-twice":
		// Hangs until its marker says it did so twice, then passes.
		marker := os.Getenv("MULIX_QUALITY_FLAKY")
		seen, _ := os.ReadFile(marker)
		if len(seen) < 2 {
			_ = os.WriteFile(marker, append(seen, 'x'), 0600)
			time.Sleep(10 * time.Second)
		}
		event("pass")
	case "fail-slow-pass":
		// Fails, then hangs, then passes.
		marker := os.Getenv("MULIX_QUALITY_FLAKY")
		seen, _ := os.ReadFile(marker)
		_ = os.WriteFile(marker, append(seen, 'x'), 0600)
		switch len(seen) {
		case 0:
			event("fail")
			os.Exit(1)
		case 1:
			time.Sleep(10 * time.Second)
		}
		event("pass")
	case "pass-then-die":
		event("pass")
		if self, err := os.FindProcess(os.Getpid()); err == nil {
			_ = self.Kill()
		}
		time.Sleep(10 * time.Second)
	case "pass-exit-137", "fail-exit-137":
		event(strings.TrimSuffix(mode, "-exit-137"))
		os.Exit(137)
	case "pass-overflow", "noisy-pass":
		event("pass")
		stream := os.Stdout
		if mode == "noisy-pass" {
			stream = os.Stderr
		}
		for range outputLimit/8192 + 1 {
			_, _ = stream.Write(bytes.Repeat([]byte{'\n'}, 8192))
		}
	case "go-killed":
		fmt.Println(`{"Action":"run","Package":"fixture","Test":"TestValue"}`)
		fmt.Println(`{"Action":"pass","Package":"fixture","Test":"TestValue"}`)
		fmt.Println(`{"Action":"run","Package":"fixture","Test":"TestBig"}`)
		fmt.Println(`{"Action":"output","Package":"fixture","Test":"TestBig","Output":"signal: killed\n"}`)
		fmt.Println(`{"Action":"output","Package":"fixture","Output":"FAIL\tfixture\t0.327s\n"}`)
		fmt.Println(`{"Action":"fail","Package":"fixture"}`)
		os.Exit(1)
	case "go-build-and-fail":
		fmt.Println(`{"Action":"run","Package":"fixture","Test":"TestValue"}`)
		fmt.Println(`{"Action":"fail","Package":"fixture","Test":"TestValue"}`)
		fmt.Println(`{"Action":"fail","Package":"fixture"}`)
		fmt.Println(`{"Action":"fail","Package":"broken-dependency"}`)
		os.Exit(1)
	case "go-cached":
		fmt.Println(`{"Action":"run","Package":"fixture","Test":"TestValue"}`)
		fmt.Println(`{"Action":"pass","Package":"fixture","Test":"TestValue"}`)
		fmt.Println(`{"Action":"output","Package":"fixture","Output":"ok  \tfixture\t(cached)\n"}`)
		fmt.Println(`{"Action":"pass","Package":"fixture"}`)
	case "go-restarted-incomplete":
		fmt.Println(`{"Action":"run","Package":"fixture","Test":"TestValue"}`)
		fmt.Println(`{"Action":"pass","Package":"fixture","Test":"TestValue"}`)
		fmt.Println(`{"Action":"run","Package":"fixture","Test":"TestValue"}`)
	case "go-pass":
		fmt.Println(`{"Action":"run","Package":"fixture","Test":"TestValue"}`)
		fmt.Println(`{"Action":"pass","Package":"fixture","Test":"TestValue"}`)
		fmt.Println(`{"Action":"pass","Package":"fixture"}`)
	case "go-fail":
		fmt.Println(`{"Action":"run","Package":"fixture","Test":"TestValue"}`)
		fmt.Println(`{"Action":"fail","Package":"fixture","Test":"TestValue"}`)
		fmt.Println(`{"Action":"fail","Package":"fixture"}`)
		os.Exit(1)
	}
	os.Exit(0)
}
func processPolicy(t *testing.T, p Project, mode string) Policy {
	t.Helper()
	t.Setenv("MULIX_QUALITY_PROCESS", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	format := "json"
	if strings.HasPrefix(mode, "go-") {
		format = "go-json"
	}
	policy := Policy{Schema: "mulix.quality.v1", Suites: []Suite{{ID: "unit", Command: []string{exe, "-test.run=^TestQualityProcess$", "--", mode}, CWD: ".", Format: format, TimeoutSeconds: 5}}}
	data, err := yaml.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	put(t, p.Root, PolicyPath, string(data))
	return policy
}

// finalRun takes a final run of what is on disk now.
func finalRun(t *testing.T, p Project, opts RunOptions, mapping ...AcceptanceEntry) (RunRecord, error) {
	t.Helper()
	return Run(t.Context(), p, mustLoadQualityContract(t, p).ForFinal(mapping), t.TempDir(), opts)
}

func TestRunRejectsFalseSuccess(t *testing.T) {
	for _, mode := range []string{"false-pass", "empty", "skip", "missing", "malformed", "duplicate", "mutate", "go-cached", "go-restarted-incomplete"} {
		t.Run(mode, func(t *testing.T) {
			p := fixture(t)
			processPolicy(t, p, mode)
			r, err := finalRun(t, p, RunOptions{}, provenByUnit)
			if err == nil || r.Success {
				t.Fatalf("%s accepted: %+v, %v", mode, r, err)
			}
		})
	}
}

// A package that did not build keeps the suite's results from being taken as
// complete, whatever its other tests said.
func TestRunRejectsUnrelatedPackageBuildFailure(t *testing.T) {
	p := fixture(t)
	processPolicy(t, p, "go-build-and-fail")
	r, err := finalRun(t, p, RunOptions{}, provenByUnit)
	requireRunError(t, r, err, "build failure", "broken-dependency")
	if len(r.Suites[0].Tests) != 0 {
		t.Fatalf("a failing test hid another package's build failure: %+v", r.Suites[0])
	}
}

func TestRunJudgesTheActualProcess(t *testing.T) {
	p := fixture(t)
	processPolicy(t, p, "value")
	failed, err := finalRun(t, p, RunOptions{}, provenByUnit)
	requireRunError(t, failed, err, "suite unit failed (exit 1)")
	put(t, p.Root, "value.go", "package fixture\n// implemented\n")
	passed, err := finalRun(t, p, RunOptions{}, provenByUnit)
	if err != nil || !passed.Success || passed.Suites[0].Passed != 1 || passed.Suites[0].ExitCode != 0 || failed.Suites[0].Failed != 1 {
		t.Fatalf("not the process's own results: %v %+v %+v", err, failed, passed)
	}
}
func TestRunGoJSONAndCancelledProcess(t *testing.T) {
	p := fixture(t)
	processPolicy(t, p, "go-pass")
	if r, err := finalRun(t, p, RunOptions{}, provenByUnit); err != nil || r.Suites[0].Passed != 1 {
		t.Fatalf("passing go test JSON: %v %+v", err, r.Suites)
	}
	processPolicy(t, p, "go-fail")
	r, err := finalRun(t, p, RunOptions{}, provenByUnit)
	requireRunError(t, r, err, "suite unit failed (exit 1)")
	if r.Suites[0].Failed != 1 {
		t.Fatalf("failing go test JSON: %+v", r.Suites[0])
	}

	processPolicy(t, p, "sleep")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	r, err = Run(ctx, p, mustLoadQualityContract(t, p).ForFinal([]AcceptanceEntry{provenByUnit}), t.TempDir(), RunOptions{})
	if err == nil || r.Success {
		t.Fatal("cancelled process accepted")
	}
}
func TestVerificationNeedsThisChangesOwnRun(t *testing.T) {
	p := fixture(t)
	processPolicy(t, p, "pass")
	put(t, p.Root, p.ReportPath, approvedReview)
	record, err := finalRun(t, p, RunOptions{}, provenByUnit)
	if err != nil {
		t.Fatal(err)
	}
	record.ReportDigest = ReportDigest([]byte(approvedReview))
	c := mustLoadQualityContract(t, p)
	if err := ValidateVerification(t.Context(), p, c, &record); err != nil {
		t.Fatal(err)
	}
	requireQualityError(t, ValidateVerification(t.Context(), p, c, nil), "no final run; run mulix verify")

	other := fixture(t)
	processPolicy(t, other, "pass")
	put(t, other.Root, other.ReportPath, approvedReview)
	requireQualityError(t, ValidateVerification(t.Context(), other, mustLoadQualityContract(t, other), &record), "belongs to another change/project")
	foreign := record
	foreign.Snapshot.Change = "other"
	requireQualityError(t, ValidateVerification(t.Context(), p, c, &foreign), "belongs to another change/project")
	failed := record
	failed.Success, failed.Error = false, "suite unit failed"
	requireQualityError(t, ValidateVerification(t.Context(), p, c, &failed), "is not successful")
	processPolicy(t, p, "fail")
	requireQualityError(t, ValidateVerification(t.Context(), p, mustLoadQualityContract(t, p), &record), "")
}
func TestVerificationBindsCurrentSourceAndReport(t *testing.T) {
	p := fixture(t)
	processPolicy(t, p, "pass")
	put(t, p.Root, p.ReportPath, approvedReview)
	record, err := finalRun(t, p, RunOptions{}, provenByUnit)
	if err != nil {
		t.Fatal(err)
	}
	record.ReportDigest = ReportDigest([]byte(approvedReview))
	c := mustLoadQualityContract(t, p)
	if err := ValidateVerification(t.Context(), p, c, &record); err != nil {
		t.Fatal(err)
	}
	put(t, p.Root, "value.go", "package fixture\n// changed after verification\n")
	requireQualityError(t, ValidateVerification(t.Context(), p, c, &record), "verification is stale")
	put(t, p.Root, "value.go", exactValueImplementation)
	put(t, p.Root, p.ReportPath, approvedReview+"edited after verification\n")
	requireQualityError(t, ValidateVerification(t.Context(), p, c, &record), "report changed after execution")
}
func TestReviewRequiresNoBlockingFindings(t *testing.T) {
	for _, text := range []string{"# all good\n", strings.Replace(approvedReview, "blocking: []", "blocking: [data loss]", 1), strings.Replace(approvedReview, "result: approved", "result: pending", 1)} {
		if err := validateReview([]byte(text)); err == nil {
			t.Fatalf("review accepted: %s", text)
		}
	}
	if err := validateReview([]byte(approvedReview)); err != nil {
		t.Fatal(err)
	}
}
func TestRunRecordRoundTrip(t *testing.T) {
	p := fixture(t)
	processPolicy(t, p, "pass")
	r, err := finalRun(t, p, RunOptions{}, provenByUnit)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var restored RunRecord
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.ID == "" || restored.Snapshot != r.Snapshot || restored.Suites[0].Command[0] == "" {
		t.Fatal("record lost execution identity")
	}
}
