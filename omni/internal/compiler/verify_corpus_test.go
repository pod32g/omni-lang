package compiler

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/omni-lang/omni/internal/passes"
)

// corpusFiles returns every .omni file under examples/, tests/ and std/.
func corpusFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, root := range []string{"../../examples", "../../tests", "../../std"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && strings.HasSuffix(path, ".omni") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
	sort.Strings(files)
	return files
}

// TestVerifyCorpus lowers every program in the repository (with both the VM
// and the C backend's import handling, so std modules are lowered too) and
// requires the MIR to pass the verifier, both before and after O2.
func TestVerifyCorpus(t *testing.T) {
	if testing.Short() {
		t.Skip("corpus verification skipped in -short mode")
	}
	files := corpusFiles(t)
	if len(files) == 0 {
		t.Fatal("no corpus files found")
	}
	verified, frontendErrs := 0, 0
	var buildTime, verifyTime, optTime time.Duration
	instsBefore, instsAfter, blocksBefore, blocksAfter := 0, 0, 0, 0
	removedBy := map[string]int{}
	changedBy := map[string]int{}
	blocksRemovedBy := map[string]int{}
	for _, f := range files {
		for _, backend := range []string{"vm", "c"} {
			start := time.Now()
			mod, err := BuildMIR(f, backend, false)
			buildTime += time.Since(start)
			if err != nil {
				// Programs rejected by the frontend (negative tests, unsupported
				// features) are not the verifier's concern.
				frontendErrs++
				continue
			}
			start = time.Now()
			err = passes.Verify(mod)
			verifyTime += time.Since(start)
			if err != nil {
				t.Errorf("%s [%s]: %v", f, backend, err)
				continue
			}
			start = time.Now()
			stats, err := passes.Optimize(mod, "O2")
			optTime += time.Since(start)
			if err != nil {
				t.Errorf("%s [%s] O2: %v", f, backend, err)
				continue
			}
			if len(stats.Passes) > 0 {
				instsBefore += stats.Passes[0].InstsBefore
				blocksBefore += stats.Passes[0].BlocksBefore
				last := stats.Passes[len(stats.Passes)-1]
				instsAfter += last.InstsAfter
				blocksAfter += last.BlocksAfter
			}
			for _, p := range stats.Passes {
				removedBy[p.Name] += p.InstsBefore - p.InstsAfter
				blocksRemovedBy[p.Name] += p.BlocksBefore - p.BlocksAfter
				changedBy[p.Name] += p.FuncsChanged
			}
			verified++
		}
	}
	t.Logf("corpus: %d files, %d (file,backend) pairs verified, %d rejected by frontend", len(files), verified, frontendErrs)
	t.Logf("O2: instructions %d -> %d, blocks %d -> %d", instsBefore, instsAfter, blocksBefore, blocksAfter)
	names := make([]string, 0, len(removedBy))
	for n := range removedBy {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		t.Logf("  %-12s removed %6d instructions, %5d blocks; changed %5d functions", n, removedBy[n], blocksRemovedBy[n], changedBy[n])
	}
	t.Logf("time: frontend+builder %v, verify %v, optimize (incl. per-pass verify) %v", buildTime, verifyTime, optTime)
}
