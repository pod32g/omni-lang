// Package differential runs OmniLang programs on every backend (the C
// backend at -O0 and -O2, and the omnir VM without and with MIR -O2 passes) and checks that stdout, stderr
// and exit status agree with each other and, where known, with the result
// required by docs/spec/semantics.md.
//
// Environment:
//
//	OMNI_DIFF_N         number of random programs (default 50)
//	OMNI_DIFF_SEED      first random seed (default 1)
//	OMNI_DIFF_FAILDIR   where mismatching programs are written
//	                    (default $TMPDIR/omni-diff-failures)
//	OMNI_DIFF_SANITIZE  =1 compiles C with -fsanitize=address,undefined
//	OMNI_DIFF_TIMEOUT   per-process timeout (default 10s)
//	                    (cross-compilation gets at least crossTimeout)
package differential

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

var (
	omnicBin   string
	omnirBin   string
	omniRoot   string // the omni/ module directory
	runTimeout = 10 * time.Second
)

func TestMain(m *testing.M) {
	code, err := setup(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "differential:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func setup(m *testing.M) (int, error) {
	root, err := filepath.Abs("../..")
	if err != nil {
		return 0, err
	}
	omniRoot = root
	if v := os.Getenv("OMNI_DIFF_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return 0, fmt.Errorf("OMNI_DIFF_TIMEOUT: %w", err)
		}
		runTimeout = d
	}
	binDir, err := os.MkdirTemp("", "omni-diff-bin-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(binDir)
	// Build fresh binaries so results never come from a stale bin/.
	omnicBin = filepath.Join(binDir, "omnic")
	omnirBin = filepath.Join(binDir, "omnir")
	for bin, pkg := range map[string]string{omnicBin: "./cmd/omnic", omnirBin: "./cmd/omnir"} {
		cmd := exec.Command("go", "build", "-o", bin, pkg)
		cmd.Dir = omniRoot
		if out, err := cmd.CombinedOutput(); err != nil {
			return 0, fmt.Errorf("go build %s: %v\n%s", pkg, err, out)
		}
	}
	return m.Run(), nil
}

// outcome is everything a program run observably produces.
type outcome struct {
	Stdout string
	Stderr string
	Exit   int
}

func (o outcome) String() string {
	return fmt.Sprintf("exit=%d\n--- stdout ---\n%s--- stderr ---\n%s", o.Exit, o.Stdout, o.Stderr)
}

// backend runs an .omni file and returns its outcome. A non-nil error means
// the program could not be run at all (e.g. C compilation failed).
type backend struct {
	name string
	run  func(t *testing.T, src string, args []string) (outcome, error)
}

var backends = []backend{
	{"vm", runVM},
	{"vm-O2", func(t *testing.T, src string, args []string) (outcome, error) {
		return execute(filepath.Dir(src), omnirBin, append([]string{"-O", "O2", src}, args...)...)
	}},
	{"c-O0", func(t *testing.T, src string, args []string) (outcome, error) { return runC(t, src, "O0", args) }},
	{"c-O2", func(t *testing.T, src string, args []string) (outcome, error) { return runC(t, src, "O2", args) }},
}

func baseEnv() []string {
	rt := filepath.Join(omniRoot, "runtime", "posix")
	env := append(os.Environ(),
		"DYLD_LIBRARY_PATH="+joinPath(rt, os.Getenv("DYLD_LIBRARY_PATH")),
		"LD_LIBRARY_PATH="+joinPath(rt, os.Getenv("LD_LIBRARY_PATH")),
		"OMNI_STD_PATH="+omniRoot,
		// Programs leak by design today; only report real memory errors.
		"ASAN_OPTIONS=detect_leaks=0",
		// Silences macOS's "nano zone abandoned" ASan warning on stderr.
		"MallocNanoZone=0",
	)
	if os.Getenv("OMNI_DIFF_SANITIZE") == "1" {
		flags := strings.TrimSpace(os.Getenv("OMNI_CFLAGS") + " -fsanitize=address,undefined -fno-sanitize-recover=undefined -g")
		env = append(env, "OMNI_CFLAGS="+flags)
	}
	return env
}

// execute runs name with args under the per-process timeout.
func execute(dir, name string, args ...string) (outcome, error) {
	return executeTimeout(runTimeout, dir, name, args...)
}

// executeTimeout runs name with args, killing it after timeout.
func executeTimeout(timeout time.Duration, dir, name string, args ...string) (outcome, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = baseEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := outcome{Stdout: stdout.String(), Stderr: stderr.String()}
	if ctx.Err() != nil {
		return out, fmt.Errorf("timed out after %s", timeout)
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr) && exitErr.ExitCode() >= 0:
		out.Exit = exitErr.ExitCode()
	case errors.As(err, &exitErr):
		// Killed by a signal (e.g. SIGSEGV, SIGABRT from a sanitizer).
		out.Exit = -1
		out.Stderr += fmt.Sprintf("[killed: %v]\n", err)
	default:
		return out, err
	}
	return out, nil
}

func runVM(t *testing.T, src string, args []string) (outcome, error) {
	return execute(filepath.Dir(src), omnirBin, append([]string{src}, args...)...)
}

func runC(t *testing.T, src, opt string, args []string) (outcome, error) {
	exe := filepath.Join(t.TempDir(), "prog-"+opt)
	// Run omnic from the module root so it finds runtime/.
	res, err := execute(omniRoot, omnicBin, "-backend", "c", "-emit", "exe", "-O", opt, "-o", exe, src)
	if err != nil || res.Exit != 0 {
		return outcome{}, fmt.Errorf("omnic -O %s failed (%v):\n%s%s", opt, err, res.Stdout, res.Stderr)
	}
	return execute(filepath.Dir(src), exe, args...)
}

// runAll runs src on every backend with the command-line arguments args.
func runAll(t *testing.T, src string, args ...string) (map[string]outcome, map[string]error) {
	outs := map[string]outcome{}
	errs := map[string]error{}
	for _, b := range backends {
		o, err := b.run(t, src, args)
		if err != nil {
			errs[b.name] = err
			continue
		}
		outs[b.name] = o
	}
	return outs, errs
}

// diffOutcomes describes how the backends disagree with each other and with
// want (if non-nil). It returns "" when everything matches.
func diffOutcomes(outs map[string]outcome, errs map[string]error, want *outcome) string {
	var b strings.Builder
	for _, be := range backends {
		if err, ok := errs[be.name]; ok {
			fmt.Fprintf(&b, "[%s] could not run: %v\n", be.name, err)
		}
	}
	ref, refName := want, "spec"
	if ref == nil {
		for _, be := range backends {
			if o, ok := outs[be.name]; ok {
				o := o
				ref, refName = &o, be.name
				break
			}
		}
	}
	if ref == nil {
		return b.String()
	}
	for _, be := range backends {
		o, ok := outs[be.name]
		if !ok || o == *ref {
			continue
		}
		fmt.Fprintf(&b, "[%s] differs from [%s]:\n%s\n[%s]:\n%s\n", be.name, refName, o, refName, *ref)
	}
	return b.String()
}

// directive returns the value of a `// name: value` comment in src.
func directive(src, name string) (string, bool) {
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "// "+name+":"); ok {
			return strings.TrimSpace(rest), true
		}
	}
	return "", false
}

// expectedOutcome loads the spec-mandated outcome for a corpus program:
// <name>.stdout (required), <name>.stderr (optional, default empty) and a
// `// exit: N` directive (default 0). It returns nil without a .stdout file.
func expectedOutcome(t *testing.T, path, src string) *outcome {
	base := strings.TrimSuffix(path, ".omni")
	stdout, err := os.ReadFile(base + ".stdout")
	if err != nil {
		return nil
	}
	want := outcome{Stdout: string(stdout)}
	if stderr, err := os.ReadFile(base + ".stderr"); err == nil {
		want.Stderr = string(stderr)
	}
	if v, ok := directive(src, "exit"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			t.Fatalf("%s: bad exit directive %q", path, v)
		}
		want.Exit = n
	}
	return &want
}

func failDir() string {
	if d := os.Getenv("OMNI_DIFF_FAILDIR"); d != "" {
		return d
	}
	return filepath.Join(os.TempDir(), "omni-diff-failures")
}

// joinPath prepends dir to a colon-separated search path.
func joinPath(dir, path string) string {
	if path == "" {
		return dir
	}
	return dir + string(os.PathListSeparator) + path
}
