package cli

import (
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"text/tabwriter"

	"github.com/geekjam/ezpi/internal/config"
)

func printModelsUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: ezpi models [--provider P]
       ezpi models add --provider ID --protocol P [flags]

List the models configured in models.json. Displayed values already include any
modelOverrides entry, so they match what the agent sends.

Flags for add:
      --protocol P       anthropic | openai-chat | openai-responses
                         (also anthropic-messages | openai-completions)
      --provider ID      provider key in models.json (default: from the base URL)
      --base-url URL     API base URL (default: the protocol's public endpoint)
      --model ID         model id, repeatable (comma-separated allowed)
      --api-key KEY      store KEY in auth.json (prefer --api-key-stdin)
      --api-key-stdin    read the API key from stdin instead
      --replace          replace the provider's models instead of appending
      --no-default       do not set the provider/model as the default
      --no-reasoning     do not mark new model entries reasoning: true
      --no-vision        do not mark new model entries input: ["text","image"]
      --dry-run          print the change without writing anything
  -h, --help             show this help
`)
}

// cmdModels implements ezpi models and its add subcommand.
func cmdModels(g globalFlags, args []string, s Streams) error {
	if len(args) > 0 && args[0] == "add" {
		return cmdModelsAdd(g, args[1:], s)
	}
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
	fmt.Fprintln(tw, "PROVIDER\tMODEL\tCONTEXT\tMAX\tREASONING\tVISION")
	rows := 0
	for _, p := range providers {
		for _, m := range p.Models {
			// Show the values the agent would use, modelOverrides included.
			effective := p.EffectiveModel(m)
			reasoning := "no"
			if effective.Reasoning {
				reasoning = "yes"
			}
			vision := "no"
			for _, modality := range effective.Input {
				if modality == "image" {
					vision = "yes"
					break
				}
			}
			fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%s\t%s\n", p.ID, effective.ID, effective.ContextWindow, effective.MaxTokens, reasoning, vision)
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
