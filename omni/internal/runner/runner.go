package runner

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/omni-lang/omni/internal/compiler"
	"github.com/omni-lang/omni/internal/logging"
	"github.com/omni-lang/omni/internal/passes"
	"github.com/omni-lang/omni/internal/vm"
)

// Execute compiles and executes the provided OmniLang source via the VM backend
// without MIR optimisation.
func Execute(path string, args []string, verbose bool) (vm.Result, error) {
	return ExecuteOpt(path, args, verbose, "O0")
}

// ExecuteOpt is Execute with an explicit MIR optimisation level (O0-O3).
func ExecuteOpt(path string, args []string, verbose bool, optLevel string) (vm.Result, error) {
	if filepath.Ext(path) != ".omni" {
		return vm.Result{}, fmt.Errorf("%s: unsupported input (expected .omni)", path)
	}
	vm.SetCLIArgs(args)
	defer vm.SetCLIArgs(nil)

	logger := logging.Logger()
	if verbose {
		logger.DebugFields("Running program", logging.String("path", path))
		logger.DebugString("Parsing, type checking and building MIR...")
	}

	mirModule, err := compiler.BuildMIR(path, "vm", false)
	if err != nil {
		return vm.Result{}, err
	}

	if verbose {
		logger.DebugString("Verifying and optimizing MIR...")
	}
	if err := passes.Verify(mirModule); err != nil {
		return vm.Result{}, err
	}
	if _, err := passes.Optimize(mirModule, optLevel); err != nil {
		return vm.Result{}, err
	}

	if verbose {
		logger.DebugString("Executing program...")
	}
	result, err := vm.Execute(mirModule, "main")
	if err != nil {
		return vm.Result{}, err
	}
	if verbose {
		logger.DebugString("Execution completed!")
	}
	return result, nil
}

// Run wraps Execute and prints the result to stdout for CLI usage.
func Run(path string, args []string, verbose bool) error {
	return RunOpt(path, args, verbose, "O0")
}

// RunOpt is Run with an explicit MIR optimisation level.
func RunOpt(path string, args []string, verbose bool, optLevel string) error {
	result, err := ExecuteOpt(path, args, verbose, optLevel)
	if err != nil {
		var exitErr vm.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.Code)
		}
		return err
	}
	switch v := result.Value.(type) {
	case int:
		fmt.Println(v)
	case bool:
		if v {
			fmt.Println(1)
		} else {
			fmt.Println(0)
		}
	case string:
		fmt.Println(v)
	}
	return nil
}
