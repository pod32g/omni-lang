package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/omni-lang/omni/internal/compiler"
	"github.com/omni-lang/omni/internal/lexer"
	"github.com/omni-lang/omni/internal/logging"
)

var (
	Version   = "dev"
	BuildTime = "unknown"
)

type stringFlag struct {
	value string
	set   bool
}

func newStringFlag(defaultValue string) *stringFlag {
	return &stringFlag{value: defaultValue}
}

func (f *stringFlag) String() string {
	return f.value
}

func (f *stringFlag) Set(v string) error {
	f.value = v
	f.set = true
	return nil
}

func main() {
	var (
		backend         = flag.String("backend", "c", "code generation backend (vm|clift|c)")
		backendShort    = flag.String("b", "", "alias for -backend")
		optLevel        = flag.String("O", "O0", "optimization level (O0-O3)")
		emitFlag        = newStringFlag("exe")
		emitShort       = newStringFlag("")
		dump            = flag.String("dump", "", "dump intermediate representation (mir)")
		dumpShort       = flag.String("d", "", "alias for -dump")
		output          = flag.String("o", "", "output binary path")
		debug           = flag.Bool("debug", false, "generate debug symbols and debug information")
		debugShort      = flag.Bool("g", false, "alias for -debug")
		debugModules    = flag.Bool("debug-modules", false, "show module loading debug information")
		debugModulesSh  = flag.Bool("G", false, "alias for -debug-modules")
		emitDir         = flag.String("emit-dir", "", "directory where derived outputs are written")
		emitDirShort    = flag.String("C", "", "alias for -emit-dir")
		emitPrefix      = flag.String("emit-prefix", "", "prefix applied to derived output names")
		emitPrefixSh    = flag.String("P", "", "alias for -emit-prefix")
		noColor         = flag.Bool("no-color", false, "disable colored log output")
		quiet           = flag.Bool("quiet", false, "suppress non-error output")
		quietShort      = flag.Bool("q", false, "alias for -quiet")
		timeCompile     = flag.Bool("time", false, "print compilation timing summary")
		watchFlag       = flag.Bool("watch", false, "watch input file and recompile on changes")
		watchShort      = flag.Bool("w", false, "alias for -watch")
		jsonOutput      = flag.Bool("json", false, "output machine-readable JSON for listings")
		diagnosticsJSON = flag.Bool("diagnostics-json", false, "emit structured JSON diagnostics on failure")
		version         = flag.Bool("version", false, "print version and exit")
		versionShort    = flag.Bool("v", false, "alias for -version")
		verbose         = flag.Bool("verbose", false, "enable verbose output")
		verboseShort    = flag.Bool("V", false, "alias for -verbose")
		listBackends    = flag.Bool("list-backends", false, "list supported backends and exit")
		listBackendsSh  = flag.Bool("B", false, "alias for -list-backends")
		listEmits       = flag.Bool("list-emits", false, "list supported emit targets and exit")
		listEmitsShort  = flag.Bool("E", false, "alias for -list-emits")
		targetFlag      = flag.String("target", "", "target triple (default: host), e.g. x86_64-unknown-none")
		freestanding    = flag.Bool("freestanding", false, "compile for <host-arch>-unknown-none: no OS, libc or runtime")
		staticLink      = flag.Bool("static", false, "link the executable statically (default for *-linux-musl targets)")
		help            = flag.Bool("help", false, "show help and exit")
		showHelp        = flag.Bool("h", false, "show help and exit")
	)
	flag.Var(emitFlag, "emit", "emission format (mir|obj|exe|binary|asm)")
	flag.Var(emitShort, "e", "alias for -emit")

	positional := parseInterspersed(flag.CommandLine, os.Args[1:])

	if *emitDirShort != "" {
		*emitDir = *emitDirShort
	}
	if *emitPrefixSh != "" {
		*emitPrefix = *emitPrefixSh
	}
	if *quietShort {
		*quiet = true
	}
	if *watchShort {
		*watchFlag = true
	}
	if *backendShort != "" {
		*backend = *backendShort
	}
	if *dumpShort != "" {
		*dump = *dumpShort
	}
	if *debugShort {
		*debug = true
	}
	if *debugModulesSh {
		*debugModules = true
	}
	if emitShort.set {
		emitFlag.value = emitShort.value
		emitFlag.set = true
	}
	if *noColor {
		os.Setenv("LOG_COLORIZE", "false")
	}
	if *diagnosticsJSON {
		*jsonOutput = true
	}

	logger := logging.Logger()
	logging.SetLevel(logging.LevelInfo)
	if *quiet {
		logging.SetLevel(logging.LevelError)
	} else if *verbose || *verboseShort {
		logging.SetLevel(logging.LevelDebug)
	}

	if *listBackends || *listBackendsSh {
		printBackends(*jsonOutput)
		os.Exit(0)
	}

	if *listEmits || *listEmitsShort {
		printEmits(*jsonOutput)
		os.Exit(0)
	}

	if *version || *versionShort {
		fmt.Printf("omnic %s (built %s)\n", Version, BuildTime)
		os.Exit(0)
	}

	if *help || *showHelp {
		showUsage()
		os.Exit(0)
	}

	if len(positional) == 0 {
		logger.ErrorString("no input file specified")
		fmt.Fprintln(os.Stderr, "")
		showUsage()
		os.Exit(2)
	}
	if len(positional) > 1 {
		logger.ErrorString(fmt.Sprintf("expected exactly one input file, got %d: %s", len(positional), strings.Join(positional, " ")))
		os.Exit(2)
	}

	input := positional[0]
	emit := emitFlag.value
	isFreestanding := *freestanding || strings.HasSuffix(strings.TrimSpace(*targetFlag), "-none") || strings.HasSuffix(strings.TrimSpace(*targetFlag), "-elf")
	if !emitFlag.set && isFreestanding {
		emit = "obj"
	} else if !emitFlag.set {
		// Set appropriate defaults based on backend
		if *backend == "vm" {
			emit = "mir"
		} else if *backend == "c" {
			emit = "exe"
		} else if *backend == "clift" {
			emit = "obj"
		}
	}

	finalOutput := *output
	if finalOutput == "" {
		finalOutput = deriveOutputPath(input, emit, *emitDir, *emitPrefix)
	}

	compileAndReport := func() (string, error) {
		start := time.Now()
		outputPath, err := run(input, finalOutput, *backend, *optLevel, emit, *dump, *verbose || *verboseShort, *debug, *debugModules, *targetFlag, *freestanding, *staticLink)
		duration := time.Since(start)
		if err != nil {
			logger.ErrorString(err.Error())
			if (*jsonOutput || *diagnosticsJSON) && !*watchFlag {
				enc := json.NewEncoder(os.Stdout)
				payload := map[string]any{
					"status":    "error",
					"error":     err.Error(),
					"input":     input,
					"backend":   *backend,
					"emit":      emit,
					"output":    outputPath,
					"timestamp": time.Now().Format(time.RFC3339Nano),
				}
				if duration > 0 {
					payload["duration_ms"] = float64(duration) / float64(time.Millisecond)
				}
				if *diagnosticsJSON {
					payload["diagnostics"] = buildDiagnostics(err)
				}
				_ = enc.Encode(payload)
			}
			return outputPath, err
		}

		target := outputPath
		if target == "" {
			target = "(default)"
		}

		if *timeCompile && !*quiet && !*jsonOutput {
			logging.Logger().InfoString(fmt.Sprintf("Compiled %s -> %s in %s (backend=%s emit=%s)",
				input, target, duration.Round(time.Millisecond), *backend, emit))
		} else if !*quiet && !*jsonOutput && !*watchFlag {
			logging.Logger().InfoString(fmt.Sprintf("Compiled %s -> %s (backend=%s emit=%s)",
				input, target, *backend, emit))
		}

		if *jsonOutput && !*watchFlag {
			enc := json.NewEncoder(os.Stdout)
			result := map[string]any{
				"status":    "ok",
				"input":     input,
				"backend":   *backend,
				"emit":      emit,
				"output":    outputPath,
				"timestamp": time.Now().Format(time.RFC3339Nano),
			}
			if *timeCompile {
				result["duration_ms"] = float64(duration) / float64(time.Millisecond)
			}
			_ = enc.Encode(result)
		}

		return outputPath, nil
	}

	compileOnce := func() error {
		_, err := compileAndReport()
		return err
	}

	if *watchFlag {
		if *jsonOutput {
			logger.ErrorString("cannot use --watch together with --json")
			os.Exit(2)
		}
		if err := watchAndCompile(input, compileOnce, *quiet); err != nil {
			logger.ErrorString(err.Error())
			os.Exit(1)
		}
		return
	}

	if _, err := compileAndReport(); err != nil {
		os.Exit(1)
	}
}

func showUsage() {
	fmt.Fprintf(os.Stderr, "OmniLang Compiler (omnic) %s\n", Version)
	fmt.Fprintf(os.Stderr, "Built: %s\n\n", BuildTime)
	fmt.Fprintf(os.Stderr, "USAGE:\n")
	fmt.Fprintf(os.Stderr, "  omnic [options] <file.omni>\n\n")
	fmt.Fprintf(os.Stderr, "OPTIONS:\n")
	fmt.Fprintf(os.Stderr, "  -backend, -b string\n")
	fmt.Fprintf(os.Stderr, "        code generation backend (vm|clift|c) (default \"c\")\n")
	fmt.Fprintf(os.Stderr, "  -O string\n")
	fmt.Fprintf(os.Stderr, "        optimization level (O0-O3) (default \"O0\")\n")
	fmt.Fprintf(os.Stderr, "  -emit, -e string\n")
	fmt.Fprintf(os.Stderr, "        emission format (mir|obj|exe|binary|asm|c) (default \"exe\"; \"obj\" for freestanding)\n")
	fmt.Fprintf(os.Stderr, "  -target string\n")
	fmt.Fprintf(os.Stderr, "        target triple: host (default), <arch>-linux-gnu, <arch>-linux-musl\n")
	fmt.Fprintf(os.Stderr, "        (cross: needs zig or clang + OMNI_SYSROOT) or <arch>-unknown-none;\n")
	fmt.Fprintf(os.Stderr, "        arch is x86_64 or aarch64 (see docs/platforms.md)\n")
	fmt.Fprintf(os.Stderr, "  -static\n")
	fmt.Fprintf(os.Stderr, "        link statically (default for *-linux-musl targets)\n")
	fmt.Fprintf(os.Stderr, "  -freestanding\n")
	fmt.Fprintf(os.Stderr, "        compile for <host-arch>-unknown-none (no OS, libc or OmniLang runtime)\n")
	fmt.Fprintf(os.Stderr, "  -dump, -d string\n")
	fmt.Fprintf(os.Stderr, "        dump intermediate representation (mir)\n")
	fmt.Fprintf(os.Stderr, "  -o string\n")
	fmt.Fprintf(os.Stderr, "        output binary path\n")
	fmt.Fprintf(os.Stderr, "  -emit-dir, -C string\n")
	fmt.Fprintf(os.Stderr, "        directory for derived outputs when -o is omitted\n")
	fmt.Fprintf(os.Stderr, "  -emit-prefix, -P string\n")
	fmt.Fprintf(os.Stderr, "        prefix applied to derived output names\n")
	fmt.Fprintf(os.Stderr, "  -debug, -g\n")
	fmt.Fprintf(os.Stderr, "        generate debug symbols and debug information\n")
	fmt.Fprintf(os.Stderr, "  -debug-modules, -G\n")
	fmt.Fprintf(os.Stderr, "        show module loading debug information\n")
	fmt.Fprintf(os.Stderr, "  -verbose, -V\n")
	fmt.Fprintf(os.Stderr, "        enable verbose output\n")
	fmt.Fprintf(os.Stderr, "  -quiet, -q\n")
	fmt.Fprintf(os.Stderr, "        suppress non-error output\n")
	fmt.Fprintf(os.Stderr, "  -no-color\n")
	fmt.Fprintf(os.Stderr, "        disable colored log output\n")
	fmt.Fprintf(os.Stderr, "  -time\n")
	fmt.Fprintf(os.Stderr, "        print compilation timing summary\n")
	fmt.Fprintf(os.Stderr, "  -watch, -w\n")
	fmt.Fprintf(os.Stderr, "        watch input file for changes and recompile\n")
	fmt.Fprintf(os.Stderr, "  -json\n")
	fmt.Fprintf(os.Stderr, "        output machine-readable JSON for listings and one-shot builds\n")
	fmt.Fprintf(os.Stderr, "  -diagnostics-json\n")
	fmt.Fprintf(os.Stderr, "        include structured diagnostics in JSON output when compilation fails\n")
	fmt.Fprintf(os.Stderr, "  -version, -v\n")
	fmt.Fprintf(os.Stderr, "        print version and exit\n")
	fmt.Fprintf(os.Stderr, "  -list-backends, -B\n")
	fmt.Fprintf(os.Stderr, "        list available backends and exit\n")
	fmt.Fprintf(os.Stderr, "  -list-emits, -E\n")
	fmt.Fprintf(os.Stderr, "        list available emit targets and exit\n")
	fmt.Fprintf(os.Stderr, "  -help, -h\n")
	fmt.Fprintf(os.Stderr, "        show help and exit\n\n")
	fmt.Fprintf(os.Stderr, "EXAMPLES:\n")
	fmt.Fprintf(os.Stderr, "  omnic hello.omni                    # Compile with C backend to executable\n")
	fmt.Fprintf(os.Stderr, "  omnic -backend vm hello.omni        # Compile with VM backend to MIR\n")
	fmt.Fprintf(os.Stderr, "  omnic -backend clift hello.omni     # Compile with Cranelift backend\n")
	fmt.Fprintf(os.Stderr, "  omnic -emit mir hello.omni          # Emit MIR instead of binary\n")
	fmt.Fprintf(os.Stderr, "  omnic -verbose hello.omni           # Show compilation steps\n")
	fmt.Fprintf(os.Stderr, "  omnic -dump mir hello.omni          # Dump MIR to file\n")
	fmt.Fprintf(os.Stderr, "  omnic -target x86_64-unknown-none kernel.omni -o kernel.o  # Freestanding ELF object\n")
	fmt.Fprintf(os.Stderr, "  omnic -target x86_64-linux-musl hello.omni -o hello        # Static Linux executable\n")
	fmt.Fprintf(os.Stderr, "  omnic -emit c hello.omni            # Keep the generated C source\n")
}

func run(input, output, backend, optLevel, emit, dump string, verbose, debug, debugModules bool, targetTriple string, freestanding, static bool) (string, error) {
	if filepath.Ext(input) != ".omni" {
		return "", fmt.Errorf("%s: unsupported input (expected .omni)", input)
	}

	if output != "" {
		if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
			return "", fmt.Errorf("create output directory: %w", err)
		}
	}

	logger := logging.Logger()

	if verbose {
		logger.DebugString("Compiling " + input + "...")
		logger.DebugFields("Compilation settings",
			logging.String("backend", backend),
			logging.String("optimization", optLevel),
			logging.String("emit", emit),
		)
		if dump != "" {
			logger.DebugFields("Dump configured", logging.String("path", dump))
		}
		if output != "" {
			logger.DebugFields("Output configured", logging.String("path", output))
		}
	}

	cfg := compiler.Config{
		InputPath:    input,
		OutputPath:   output,
		Backend:      backend,
		OptLevel:     optLevel,
		Emit:         emit,
		Dump:         dump,
		DebugInfo:    debug,
		DebugModules: debugModules,
		Verbose:      verbose,
		Target:       targetTriple,
		Freestanding: freestanding,
		Static:       static,
	}

	if verbose {
		logger.DebugString("Starting compilation...")
	}

	if err := compiler.Compile(cfg); err != nil {
		if errors.Is(err, compiler.ErrNotImplemented) {
			return "", fmt.Errorf("omnic: feature not implemented: %w", err)
		}
		return "", err
	}

	if verbose {
		logger.DebugString("Compilation completed successfully!")
	}

	return cfg.OutputPath, nil
}

func deriveOutputPath(input, emit, emitDir, emitPrefix string) string {
	if emitDir == "" && emitPrefix == "" && emit == "exe" {
		return ""
	}

	dir := filepath.Dir(input)
	if emitDir != "" {
		dir = emitDir
	}
	base := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
	if emitPrefix != "" {
		base = emitPrefix + base
	}

	var ext string
	switch emit {
	case "mir":
		ext = ".mir"
	case "obj":
		ext = ".o"
	case "asm":
		ext = ".s"
	case "binary":
		ext = ".bin"
	case "exe":
		if runtime.GOOS == "windows" {
			ext = ".exe"
		}
	default:
		ext = "." + emit
	}
	return filepath.Join(dir, base+ext)
}

type backendInfo struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Default      bool     `json:"default"`
	Experimental bool     `json:"experimental,omitempty"`
	Emits        []string `json:"emits,omitempty"`
	Notes        []string `json:"notes,omitempty"`
}

func printBackends(jsonOutput bool) {
	data := []backendInfo{
		{
			Name:        "c",
			Description: "C code-generation backend (default)",
			Default:     true,
			Emits:       []string{"exe", "obj", "asm", "binary"},
		},
		{
			Name:        "vm",
			Description: "Virtual machine interpreter backend",
			Emits:       []string{"mir"},
			Notes:       []string{"emits MIR for execution with omnir"},
		},
		{
			Name:         "clift",
			Description:  "Cranelift backend",
			Experimental: true,
			Emits:        []string{"obj"},
			Notes:        []string{"requires Rust toolchain for native bridge"},
		},
	}
	if jsonOutput {
		payload := map[string]any{
			"status":   "ok",
			"backends": data,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		return
	}
	fmt.Println("Available backends:")
	for _, entry := range data {
		line := fmt.Sprintf("  %-7s- %s", entry.Name, entry.Description)
		if entry.Experimental {
			line += " (experimental)"
		} else if entry.Default {
			line += " (default)"
		}
		fmt.Println(line)
		if len(entry.Emits) > 0 {
			fmt.Printf("            emits: %s\n", strings.Join(entry.Emits, ", "))
		}
		if len(entry.Notes) > 0 {
			fmt.Printf("            notes: %s\n", strings.Join(entry.Notes, "; "))
		}
	}
}

func printEmits(jsonOutput bool) {
	type emitInfo struct {
		Name            string `json:"name"`
		Description     string `json:"description"`
		DefaultBackend  string `json:"default_backend,omitempty"`
		FileExtension   string `json:"file_extension,omitempty"`
		ProducesBinary  bool   `json:"produces_binary,omitempty"`
		RequiresLinking bool   `json:"requires_linking,omitempty"`
	}
	data := []emitInfo{
		{
			Name:           "exe",
			Description:    "Native executable (default for C backend)",
			DefaultBackend: "c",
			FileExtension:  runtimeExeExtension(),
			ProducesBinary: true,
		},
		{
			Name:           "mir",
			Description:    "OmniLang MIR (default for VM backend)",
			DefaultBackend: "vm",
			FileExtension:  ".mir",
		},
		{
			Name:            "obj",
			Description:     "Object file (used by C/Cranelift backends)",
			DefaultBackend:  "clift",
			FileExtension:   ".o",
			RequiresLinking: true,
		},
		{
			Name:           "binary",
			Description:    "Raw binary image",
			FileExtension:  ".bin",
			ProducesBinary: true,
		},
		{
			Name:          "asm",
			Description:   "Assembly listing",
			FileExtension: ".s",
		},
	}
	if jsonOutput {
		payload := map[string]any{
			"status": "ok",
			"emits":  data,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		return
	}
	fmt.Println("Available emit targets:")
	for _, entry := range data {
		fmt.Printf("  %-7s- %s\n", entry.Name, entry.Description)
		if entry.FileExtension != "" {
			fmt.Printf("            extension: %s\n", entry.FileExtension)
		}
		if entry.DefaultBackend != "" {
			fmt.Printf("            default backend: %s\n", entry.DefaultBackend)
		}
		if entry.RequiresLinking {
			fmt.Printf("            requires external linking\n")
		}
	}
}

func runtimeExeExtension() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func watchAndCompile(path string, compile func() error, quiet bool) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve path: %w", err)
	}
	dir := filepath.Dir(abs)
	base := filepath.Base(abs)

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create watcher: %w", err)
	}
	defer watcher.Close()

	if err := watcher.Add(dir); err != nil {
		return fmt.Errorf("watch directory %s: %w", dir, err)
	}

	if !quiet {
		logging.Logger().InfoFields("Watching for changes",
			logging.String("file", abs))
	}

	if err := compile(); err != nil {
		// Errors are already logged; continue watching.
	}

	debounce := time.NewTimer(time.Hour)
	debounce.Stop()

	for {
		select {
		case event := <-watcher.Events:
			if filepath.Base(event.Name) != base {
				continue
			}
			if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) == 0 {
				continue
			}
			if !debounce.Stop() {
				select {
				case <-debounce.C:
				default:
				}
			}
			debounce.Reset(200 * time.Millisecond)
		case <-debounce.C:
			if err := compile(); err != nil {
				// already logged
			}
			debounce.Stop()
		case err := <-watcher.Errors:
			logging.Logger().ErrorFields("watch error", logging.Error("error", err))
		}
	}
}

func buildDiagnostics(err error) []map[string]any {
	var diags []lexer.Diagnostic
	collectDiagnostics(err, &diags)
	if len(diags) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(diags))
	for _, d := range diags {
		entry := map[string]any{
			"file":     d.File,
			"message":  d.Message,
			"hint":     d.Hint,
			"severity": severityString(d.Severity),
			"category": d.Category,
			"span": map[string]int{
				"start_line":   d.Span.Start.Line,
				"start_column": d.Span.Start.Column,
				"end_line":     d.Span.End.Line,
				"end_column":   d.Span.End.Column,
			},
		}
		if len(d.Context) > 0 {
			entry["context"] = d.Context
			entry["context_start_line"] = d.ContextStartLine
		}
		out = append(out, entry)
	}
	return out
}

func collectDiagnostics(err error, dest *[]lexer.Diagnostic) {
	var diag lexer.Diagnostic
	if errors.As(err, &diag) {
		*dest = append(*dest, diag)
	}
	type unwrapper interface {
		Unwrap() []error
	}
	if u, ok := err.(unwrapper); ok {
		for _, inner := range u.Unwrap() {
			collectDiagnostics(inner, dest)
		}
		return
	}
	if inner := errors.Unwrap(err); inner != nil {
		collectDiagnostics(inner, dest)
	}
}

func severityString(level lexer.Severity) string {
	switch level {
	case lexer.Warning:
		return "warning"
	case lexer.Info:
		return "info"
	default:
		return "error"
	}
}

// parseInterspersed parses flags that may appear before or after positional
// arguments (e.g. `omnic file.omni -o out`). The standard flag package stops at
// the first positional argument, which silently ignored trailing options.
// A literal "--" ends flag parsing.
func parseInterspersed(fs *flag.FlagSet, args []string) []string {
	var rest []string
	for i, a := range args {
		if a == "--" {
			rest = args[i+1:]
			args = args[:i]
			break
		}
	}
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			os.Exit(2)
		}
		args = fs.Args()
		if len(args) == 0 {
			return append(positional, rest...)
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}
