package cli

import (
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"text/tabwriter"

	"github.com/cnjam/ezpi/internal/config"
)

func printModelsUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: ezpi models [--provider P]

List the models configured in models.json. The --provider flag limits the
output to one provider ID.
`)
}

// cmdModels implements ezpi models.
func cmdModels(g globalFlags, args []string, s Streams) error {
	fs := flag.NewFlagSet("models", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var provider string
	fs.StringVar(&provider, "provider", "", "only list models from this provider")
	var help bool
	addHelpFlags(fs, &help)
	g.register(fs)
	ok, err := parseCommand(fs, args, &help, printModelsUsage, s.Out)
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
		return fmt.Errorf("%w: %w", ErrConfig, err)
	}
	models, err := config.LoadModels(filepath.Join(agentDir, "models.json"))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrConfig, err)
	}

	var providers []*config.Provider
	if provider != "" {
		p, ok := models.Providers[provider]
		if !ok {
			return fmt.Errorf("unknown provider %q", provider)
		}
		providers = []*config.Provider{p}
	} else {
		providers = models.ProviderList()
	}

	tw := tabwriter.NewWriter(s.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "PROVIDER\tMODEL\tCONTEXT\tMAX\tREASONING")
	rows := 0
	for _, p := range providers {
		for _, m := range p.Models {
			reasoning := "no"
			if m.Reasoning {
				reasoning = "yes"
			}
			fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%s\n", p.ID, m.ID, m.ContextWindow, m.MaxTokens, reasoning)
			rows++
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if rows == 0 {
		fmt.Fprintln(s.Err, "no models configured")
	}
	return nil
}
