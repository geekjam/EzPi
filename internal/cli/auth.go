package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/geekjam/ezpi/internal/config"
)

func printAuthUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: ezpi auth list|set|remove

  list            show configured providers, sources and masked keys
  set PROVIDER    read an API key from the terminal and store it (0600)
  remove PROVIDER delete a provider's credential
`)
}

// cmdAuth routes the auth subcommands.
func cmdAuth(g globalFlags, args []string, s Streams) error {
	if len(args) == 0 {
		printAuthUsage(s.Err)
		return fmt.Errorf("%w: auth requires a subcommand: list, set or remove", ErrUsage)
	}
	switch args[0] {
	case "list":
		return authList(g, args[1:], s)
	case "set":
		return authSet(g, args[1:], s)
	case "remove":
		return authRemove(g, args[1:], s)
	case "help", "-h", "--help":
		printAuthUsage(s.Out)
		return nil
	default:
		return fmt.Errorf("%w: unknown auth subcommand %q", ErrUsage, args[0])
	}
}

// authList prints providers with their key source and a masked key only.
func authList(g globalFlags, args []string, s Streams) error {
	fs := flag.NewFlagSet("auth list", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var help bool
	addHelpFlags(fs, &help)
	g.register(fs)
	ok, err := parseCommand(fs, args, &help, printAuthUsage, s.Out)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", ErrUsage, fs.Arg(0))
	}

	auth, err := loadAuth(g)
	if err != nil {
		return err
	}
	providers := auth.Providers()
	if len(providers) == 0 {
		fmt.Fprintln(s.Out, "no credentials")
	} else {
		tw := tabwriter.NewWriter(s.Out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "PROVIDER\tTYPE\tSOURCE\tKEY")
		for _, provider := range providers {
			cred, _ := auth.Credential(provider)
			source, masked := maskCredential(cred)
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", provider, cred.Type, source, masked)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if warning := auth.PermWarning(); warning != "" {
		fmt.Fprintln(s.Err, "warning:", warning)
	}
	return nil
}

// authSet reads one API key and stores it in auth.json.
func authSet(g globalFlags, args []string, s Streams) error {
	fs := flag.NewFlagSet("auth set", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var help bool
	addHelpFlags(fs, &help)
	g.register(fs)
	ok, err := parseCommand(fs, args, &help, printAuthUsage, s.Out)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("%w: auth set needs exactly one provider name", ErrUsage)
	}
	provider := fs.Arg(0)

	auth, err := loadAuth(g)
	if err != nil {
		return err
	}
	key, err := readSecret(s.In, fmt.Sprintf("API key for provider %q: ", provider), s.Err)
	if err != nil {
		return err
	}
	if err := auth.Set(provider, key); err != nil {
		return err
	}
	if err := auth.Save(); err != nil {
		return fmt.Errorf("%w: %w", ErrConfig, err)
	}
	fmt.Fprintf(s.Out, "saved api key for provider %q\n", provider)
	return nil
}

// authRemove deletes one provider credential.
func authRemove(g globalFlags, args []string, s Streams) error {
	fs := flag.NewFlagSet("auth remove", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var help bool
	addHelpFlags(fs, &help)
	g.register(fs)
	ok, err := parseCommand(fs, args, &help, printAuthUsage, s.Out)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("%w: auth remove needs exactly one provider name", ErrUsage)
	}
	provider := fs.Arg(0)

	auth, err := loadAuth(g)
	if err != nil {
		return err
	}
	if !auth.Remove(provider) {
		return fmt.Errorf("no credential for provider %q", provider)
	}
	if err := auth.Save(); err != nil {
		return fmt.Errorf("%w: %w", ErrConfig, err)
	}
	fmt.Fprintf(s.Out, "removed credential for provider %q\n", provider)
	return nil
}

// loadAuth resolves the agent directory and loads auth.json.
func loadAuth(g globalFlags) (*config.Auth, error) {
	agentDir, err := resolveAgentDir(g)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrConfig, err)
	}
	auth, err := config.LoadAuth(filepath.Join(agentDir, "auth.json"))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrConfig, err)
	}
	return auth, nil
}

// maskCredential returns the key source and a masked key that never contains
// the full secret.
func maskCredential(cred config.Credential) (source, masked string) {
	if cred.Type != "api_key" {
		return cred.Type, "(unsupported)"
	}
	key := cred.Key
	switch {
	case key == "":
		return "empty", "***"
	case strings.HasPrefix(key, "$"):
		return "env", key
	case strings.HasPrefix(key, "!"):
		return "command", key
	default:
		runes := []rune(key)
		if len(runes) <= 8 {
			return "literal", strings.Repeat("*", len(runes))
		}
		return "literal", string(runes[:4]) + "…" + string(runes[len(runes)-4:])
	}
}

// readSecret reads an API key. On a terminal the input is hidden; otherwise a
// single line is read from stdin so scripts and tests can pipe it in.
func readSecret(in io.Reader, prompt string, out io.Writer) (string, error) {
	if f, ok := in.(*os.File); ok && isTerminal(f) {
		fmt.Fprint(out, prompt)
		raw, err := readPassword(f)
		fmt.Fprintln(out)
		if err != nil {
			return "", err
		}
		key := strings.TrimSpace(string(raw))
		if key == "" {
			return "", errors.New("no API key provided")
		}
		return key, nil
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	key := strings.TrimSpace(line)
	if key == "" {
		return "", errors.New("no API key provided on stdin")
	}
	return key, nil
}
