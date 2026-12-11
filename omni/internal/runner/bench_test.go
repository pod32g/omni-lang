package runner

import (
	"os"
	"path/filepath"
	"testing"
)

// Benchmarks of the VM on the programs in bench/testdata (output discarded).
// Profile with: go test ./internal/runner -run '^$' -bench VM -cpuprofile cpu.out
func benchProgram(b *testing.B, name string) {
	path := filepath.Join("..", "..", "bench", "testdata", name+".omni")
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		b.Fatal(err)
	}
	defer devnull.Close()
	null, _ := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	defer null.Close()
	stdout := os.Stdout
	os.Stdout = null
	defer func() { os.Stdout = stdout }()
	for i := 0; i < b.N; i++ {
		if _, err := Execute(path, nil, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkVMFib(b *testing.B)     { benchProgram(b, "fib") }
func BenchmarkVMLoops(b *testing.B)   { benchProgram(b, "loops") }
func BenchmarkVMCollatz(b *testing.B) { benchProgram(b, "collatz") }
