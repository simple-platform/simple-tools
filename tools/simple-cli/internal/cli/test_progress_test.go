package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"simple-cli/internal/build"
)

// testBinary is this test binary, read before any test replaces os.Args.
var testBinary = func() string {
	if abs, err := filepath.Abs(os.Args[0]); err == nil {
		return abs
	}

	return os.Args[0]
}()

// TestFakeTestRunner is the child process the progress tests run in place of
// the real test runner. Under a normal test run it has no role arguments and
// returns at once.
func TestFakeTestRunner(t *testing.T) {
	var role []string
	for i, a := range os.Args {
		if a == "--" && i+1 < len(os.Args) && os.Args[i+1] == "fake-runner" {
			role = os.Args[i+2:]
		}
	}
	if len(role) == 0 {
		return
	}

	wd, _ := os.Getwd()
	name := filepath.Base(wd)

	switch role[0] {
	case "wait":
		// Prints a marker, then waits for the test to see it and release it.
		// Output that is buffered until the runner exits never reaches the
		// test, so the release never comes and the runner fails.
		fmt.Println("RUNNER-MARKER")
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(role[1]); err == nil {
				os.Exit(0)
			}
			time.Sleep(10 * time.Millisecond)
		}
		os.Exit(1)
	case "lines":
		for i := 1; i <= 5; i++ {
			fmt.Printf("LINE %s %d\n", name, i)
			time.Sleep(20 * time.Millisecond)
		}
		os.Exit(0)
	case "stderr":
		if len(role) > 2 {
			fmt.Println("RUNNER-STDOUT-LINE")
		}
		fmt.Fprintln(os.Stderr, "RUNNER-STDERR-LINE")
		if role[1] == "fail" {
			os.Exit(1)
		}
		os.Exit(0)
	case "stdout":
		fmt.Println("RUNNER-STDOUT-LINE")
		os.Exit(0)
	}
	os.Exit(2)
}

// fakeRunner makes every target's test command the helper process above, run
// with the given role arguments.
func fakeRunner(t *testing.T, role ...string) {
	t.Helper()

	original := testCommandFunc
	testCommandFunc = func(string, ...string) *exec.Cmd {
		args := append([]string{"-test.run=^TestFakeTestRunner$", "--", "fake-runner"}, role...)

		return exec.Command(testBinary, args...)
	}
	t.Cleanup(func() { testCommandFunc = original })
}

// progressRoot builds a repository with one action per name, packages already
// reachable so that no install is attempted.
func progressRoot(t *testing.T, names ...string) string {
	t.Helper()

	root := t.TempDir()
	for _, n := range names {
		writeAction(t, root, n, actionManifest)
	}
	if err := os.MkdirAll(filepath.Join(root, "node_modules", "vitest"), 0o755); err != nil {
		t.Fatalf("could not hoist the packages: %v", err)
	}
	countInstalls(t)

	return root
}

// runCaptured runs `simple test` from root and answers with what it printed
// to stdout.
func runCaptured(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()

	oldWd, _ := os.Getwd()
	_ = os.Chdir(root)
	defer func() { _ = os.Chdir(oldWd) }()

	out, _, err := invokeTestCmd(append([]string{"test"}, args...)...)

	return out, err
}

func TestTestProgress_OneTargetStreamsWhileTheRunnerIsStillRunning(t *testing.T) {
	root := progressRoot(t, "solo")
	release := filepath.Join(t.TempDir(), "release")
	fakeRunner(t, "wait", release)

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = oldOut })

	var lines []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			line := sc.Text()
			lines = append(lines, line)
			if strings.Contains(line, "RUNNER-MARKER") {
				_ = os.WriteFile(release, nil, 0o644)
			}
		}
	}()

	resetTestCmdFlags()
	t.Chdir(root)
	RootCmd.SetArgs([]string{"test", "demo.app"})
	runErr := RootCmd.Execute()

	_ = w.Close()
	<-done
	os.Stdout = oldOut

	if runErr != nil {
		t.Fatalf("the run failed, so the output was not live: %v\n%s", runErr, strings.Join(lines, "\n"))
	}

	header, marker, finished := -1, -1, -1
	for i, l := range lines {
		if strings.HasPrefix(l, "==> Started") {
			t.Errorf("a one-target run printed %q:\n%s", l, strings.Join(lines, "\n"))
		}
		switch {
		case strings.HasPrefix(l, "==> Testing solo") && header < 0:
			header = i
		case strings.Contains(l, "RUNNER-MARKER"):
			marker = i
		case strings.HasPrefix(l, "==> Finished solo"):
			finished = i
		}
	}
	if header < 0 || marker < 0 || finished < 0 || header >= marker || marker >= finished {
		t.Errorf("want Testing, marker, Finished in that order, got %d, %d, %d:\n%s", header, marker, finished, strings.Join(lines, "\n"))
	}
}

func TestTestProgress_SeveralTargetsAnnounceStartAndKeepBlocksApart(t *testing.T) {
	root := progressRoot(t, "alpha", "beta")
	fakeRunner(t, "lines")

	out, err := runCaptured(t, root, "demo.app")
	if err != nil {
		t.Fatalf("run failed: %v\n%s", err, out)
	}

	if strings.Contains(out, "==> Finished") {
		t.Errorf("a several-target run printed a Finished line:\n%s", out)
	}

	lines := strings.Split(out, "\n")
	for _, name := range []string{"alpha", "beta"} {
		start, header := -1, -1
		var tagged []int
		for i, l := range lines {
			switch {
			case l == "==> Started "+name:
				start = i
			case strings.HasPrefix(l, "==> Testing "+name+" (took"):
				header = i
			case strings.HasPrefix(l, "LINE "+name+" "):
				tagged = append(tagged, i)
			}
		}
		if start < 0 || header < 0 || start >= header {
			t.Errorf("%s: want a Started line before its block, got start %d, header %d:\n%s", name, start, header, out)
			continue
		}
		if len(tagged) != 5 {
			t.Errorf("%s: want 5 lines, got %d:\n%s", name, len(tagged), out)
			continue
		}
		for j, idx := range tagged {
			if idx != header+1+j {
				t.Errorf("%s: its lines are not contiguous under its header:\n%s", name, out)
				break
			}
		}
	}
}

func TestTestProgress_StreamingShowsStderrOnlyOnFailure(t *testing.T) {
	root := progressRoot(t, "solo")

	fakeRunner(t, "stderr", "pass")
	out, err := runCaptured(t, root, "demo.app")
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if strings.Contains(out, "RUNNER-STDERR-LINE") {
		t.Errorf("stderr shown for a passing run:\n%s", out)
	}
	if !strings.Contains(out, "==> Finished solo") {
		t.Errorf("no Finished line, so the run did not stream:\n%s", out)
	}

	fakeRunner(t, "stderr", "fail", "with-stdout")
	out, err = runCaptured(t, root, "demo.app")
	if err == nil {
		t.Error("want an error from a failing run")
	}
	if !strings.Contains(out, "==> Finished solo") {
		t.Errorf("no Finished line, so the run did not stream:\n%s", out)
	}
	stdoutAt := strings.Index(out, "RUNNER-STDOUT-LINE")
	stderrAt := strings.Index(out, "RUNNER-STDERR-LINE")
	if stderrAt < 0 {
		t.Errorf("stderr missing for a failing run:\n%s", out)
	}
	if stdoutAt < 0 || stdoutAt > stderrAt {
		t.Errorf("want the stdout line before the stderr line:\n%s", out)
	}
}

func TestTestProgress_AFailedInstallLeavesOneTargetToStream(t *testing.T) {
	root := t.TempDir()
	writeAction(t, root, "broken", actionManifest)
	writeAction(t, root, "fine", actionManifest)

	original := build.EnsureDependenciesFunc
	build.EnsureDependenciesFunc = func(dir string) error {
		if filepath.Base(dir) == "broken" {
			return errors.New("registry unreachable")
		}

		return nil
	}
	t.Cleanup(func() { build.EnsureDependenciesFunc = original })

	fakeRunner(t, "lines")

	out, err := runCaptured(t, root, "demo.app")
	if err == nil {
		t.Error("want an error: the failed install counts as a failed suite")
	}
	for _, want := range []string{"==> Testing fine", "==> Finished fine"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "==> Started") {
		t.Errorf("one runnable target printed a Started line:\n%s", out)
	}
}

func TestTestProgress_JSONModePrintsNothingFromTheRunner(t *testing.T) {
	root := progressRoot(t, "solo")
	fakeRunner(t, "stdout")

	out, err := runCaptured(t, root, "demo.app", "--json")
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	for _, bad := range []string{"RUNNER-STDOUT-LINE", "==> Testing", "==> Started", "==> Finished"} {
		if strings.Contains(out, bad) {
			t.Errorf("--json output contains %q:\n%s", bad, out)
		}
	}
}
