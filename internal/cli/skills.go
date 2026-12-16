package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/geekjam/ezpi/internal/config"
)

func printSkillsUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: ezpi skills [--json]

List the skills ezpi would load: user skills from <agent-dir>/skills and, when
the working directory is trusted, project skills from <repo>/.ezpi/skills.
Skill instructions are not loaded; only names, descriptions, and paths.

Flags:
      --json        print the list as JSON
  -h, --help        show this help
`)
}

// cmdSkills lists discovered skills (README.md §5.1).
func cmdSkills(g globalFlags, args []string, streams Streams) error {
	fs := flag.NewFlagSet("skills", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var help, asJSON bool
	fs.BoolVar(&asJSON, "json", false, "print JSON")
	addHelpFlags(fs, &help)
	g.register(fs)
	ok, err := parseCommand(fs, args, &help, printSkillsUsage, streams.Out)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", ErrUsage, fs.Arg(0))
	}

	agentDir, err := resolveAgentDir(g)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	settings, err := loadSettings(agentDir)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	resources, err := loadResources(agentDir, cwd, settings)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	for _, warning := range resources.Warnings {
		fmt.Fprintf(streams.Err, "warning: %s\n", warning)
	}
	if !resources.Trusted && config.HasProjectResources(resources.ProjectRoot) {
		fmt.Fprintln(streams.Err, "note: project skills are not loaded because the directory is not trusted (use /trust in the TUI)")
	}

	if asJSON {
		type skillJSON struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Path        string `json:"path"`
			Scope       string `json:"scope"`
		}
		payload := struct {
			Skills []skillJSON `json:"skills"`
		}{}
		for _, skill := range resources.Skills {
			payload.Skills = append(payload.Skills, skillJSON{
				Name:        skill.Name,
				Description: skill.Description,
				Path:        skill.Path,
				Scope:       skill.Scope,
			})
		}
		return json.NewEncoder(streams.Out).Encode(payload)
	}

	if len(resources.Skills) == 0 {
		fmt.Fprintln(streams.Out, "no skills found")
		return nil
	}
	for i, skill := range resources.Skills {
		if i > 0 {
			fmt.Fprintln(streams.Out)
		}
		fmt.Fprintf(streams.Out, "%s (%s)\n", skill.Name, skill.Scope)
		fmt.Fprintf(streams.Out, "  %s\n", oneLine(skill.Description))
		fmt.Fprintf(streams.Out, "  %s\n", skill.Path)
	}
	return nil
}

func oneLine(text string) string {
	runes := []rune(text)
	for i, r := range runes {
		if r == '\n' || r == '\r' || r == '\t' {
			runes[i] = ' '
		}
	}
	return string(runes)
}
