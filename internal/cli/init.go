package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const initUsageText = `Usage: ezpi init [--from-pi] [--from DIR] [--force] [--dry-run]

Creates the ezpi agent directory (default ~/.ezpi) and its skills/, prompts/
and themes/ subdirectories. With --from-pi (or --from DIR) the configuration
files of a pi agent directory are copied over; sessions, extensions and
models-store.json are not copied.

Flags:
      --from-pi        copy configuration from ~/.pi/agent
      --from DIR       copy configuration from DIR instead
      --force          overwrite existing files (each one is backed up first)
      --dry-run        print what would happen without writing anything
  -h, --help           show this help
`

// initCopyFiles are copied when --from-pi/--from is given. sessions/, ezpi/,
// extensions/, npm/, bin/, models-store.json and *.bak* are deliberately left
// behind (README.md §4.5).
var initCopyFiles = []string{
	"settings.json",
	"models.json",
	"auth.json",
	"mcp.json",
	"trust.json",
	"keybindings.json",
	"ezpi.json",
	"AGENTS.md",
	"CLAUDE.md",
	"SYSTEM.md",
	"APPEND_SYSTEM.md",
}

// initCopyDirs are copied recursively when --from-pi/--from is given.
var initCopyDirs = []string{"skills", "prompts", "themes"}

// cmdInit implements `ezpi init` (README.md §5.1).
func cmdInit(g globalFlags, args []string, s Streams) error {
	var (
		fromPI bool
		from   string
		force  bool
		dryRun bool
		help   bool
	)
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&fromPI, "from-pi", false, "copy configuration from ~/.pi/agent")
	fs.StringVar(&from, "from", "", "copy configuration from DIR")
	fs.BoolVar(&force, "force", false, "overwrite existing files")
	fs.BoolVar(&dryRun, "dry-run", false, "print the plan without writing")
	addHelpFlags(fs, &help)
	if ok, err := parseCommand(fs, args, &help, func(w io.Writer) { fmt.Fprint(w, initUsageText) }, s.Out); err != nil {
		return err
	} else if !ok {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", ErrUsage, fs.Arg(0))
	}
	agentDir, err := resolveAgentDir(g)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	source := ""
	switch {
	case from != "":
		source = from
	case fromPI:
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return fmt.Errorf("%w: cannot find ~/.pi/agent: %v", ErrConfig, homeErr)
		}
		source = filepath.Join(home, ".pi", "agent")
	}
	if source != "" {
		absSource, absErr := filepath.Abs(source)
		if absErr != nil {
			return fmt.Errorf("%w: %v", ErrConfig, absErr)
		}
		absTarget, absErr := filepath.Abs(agentDir)
		if absErr != nil {
			return fmt.Errorf("%w: %v", ErrConfig, absErr)
		}
		if absSource == absTarget {
			return fmt.Errorf("%w: source and agent directory are the same: %s", ErrUsage, absSource)
		}
		info, statErr := os.Stat(absSource)
		if statErr != nil {
			return fmt.Errorf("%w: %v", ErrConfig, statErr)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: %s is not a directory", ErrConfig, absSource)
		}
		source = absSource
	}

	report := newInitReport(s.Out, dryRun)
	if err := report.ensureDirs(agentDir); err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	if source != "" {
		for _, name := range initCopyFiles {
			if err := report.copyFile(source, agentDir, name, force); err != nil {
				return fmt.Errorf("%w: %v", ErrConfig, err)
			}
		}
		for _, name := range initCopyDirs {
			if err := report.copyDir(source, agentDir, name, force); err != nil {
				return fmt.Errorf("%w: %v", ErrConfig, err)
			}
		}
	} else if err := report.ensureSettings(agentDir); err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	fmt.Fprintf(s.Out, "agent dir: %s\n", agentDir)
	if !fileExists(filepath.Join(agentDir, "models.json")) {
		fmt.Fprintln(s.Out, "next: ezpi setup (configure a model) or ezpi models add")
	}
	fmt.Fprintln(s.Out, "next: ezpi doctor")
	return nil
}

// initReport writes the per-file outcome lines of `ezpi init`.
type initReport struct {
	w      io.Writer
	dryRun bool
}

func newInitReport(w io.Writer, dryRun bool) *initReport {
	return &initReport{w: w, dryRun: dryRun}
}

func (r *initReport) ensureDirs(agentDir string) error {
	for _, dir := range append([]string{agentDir}, prefixDirs(agentDir, initCopyDirs)...) {
		if r.dryRun {
			if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
				fmt.Fprintf(r.w, "would create %s\n", dir)
			}
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func prefixDirs(root string, names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, filepath.Join(root, name))
	}
	return out
}

// ensureSettings writes an empty settings.json so `/model` and friends have a
// file to write back to. It never overwrites.
func (r *initReport) ensureSettings(agentDir string) error {
	path := filepath.Join(agentDir, "settings.json")
	if _, err := os.Stat(path); err == nil {
		fmt.Fprintf(r.w, "kept %s (exists)\n", path)
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if r.dryRun {
		fmt.Fprintf(r.w, "would create %s\n", path)
		return nil
	}
	return os.WriteFile(path, []byte("{}\n"), 0o644)
}

func (r *initReport) copyFile(sourceDir, targetDir, name string, force bool) error {
	src := filepath.Join(sourceDir, name)
	info, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.IsDir() {
		return r.copyDir(sourceDir, targetDir, name, force)
	}
	dst := filepath.Join(targetDir, name)
	return r.writeFile(src, dst, info.Mode().Perm(), force)
}

func (r *initReport) copyDir(sourceDir, targetDir, name string, force bool) error {
	src := filepath.Join(sourceDir, name)
	info, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return nil
	}
	return filepath.WalkDir(src, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		// Skills are sometimes cloned repositories; VCS metadata is noise in
		// the agent directory and can be large.
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(targetDir, name, rel)
		if entry.IsDir() {
			if r.dryRun {
				return nil
			}
			return os.MkdirAll(dst, 0o755)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		return r.writeFile(path, dst, info.Mode().Perm(), force)
	})
}

// writeFile copies one file, skipping or backing up the destination according
// to force. auth.json keeps its 0600 mode.
func (r *initReport) writeFile(src, dst string, mode os.FileMode, force bool) error {
	exists := false
	if _, err := os.Stat(dst); err == nil {
		exists = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	switch {
	case r.dryRun && exists && !force:
		fmt.Fprintf(r.w, "would skip %s (exists)\n", dst)
		return nil
	case r.dryRun && exists:
		fmt.Fprintf(r.w, "would overwrite %s\n", dst)
		return nil
	case r.dryRun:
		fmt.Fprintf(r.w, "would copy %s\n", dst)
		return nil
	case exists && !force:
		fmt.Fprintf(r.w, "skipped %s (exists)\n", dst)
		return nil
	case exists:
		backup := dst + ".bak-" + time.Now().Format("20060102-150405")
		if err := os.Rename(dst, backup); err != nil {
			return err
		}
		fmt.Fprintf(r.w, "overwritten %s (backup %s)\n", dst, backup)
	default:
		fmt.Fprintf(r.w, "copied %s\n", dst)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if filepath.Base(dst) == "auth.json" {
		mode = 0o600
	}
	return os.WriteFile(dst, data, mode)
}
