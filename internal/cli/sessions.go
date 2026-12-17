package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/geekjam/ezpi/internal/config"
	"github.com/geekjam/ezpi/internal/log"
	"github.com/geekjam/ezpi/internal/pi"
)

const sessionsUsageText = `Usage: ezpi sessions list [--json]
       ezpi sessions rm ID|PATH
       ezpi sessions export ID|PATH [--format markdown|html] [--out FILE]
       ezpi sessions import FILE [--force]

Sessions live in pi's JSONL format so pi and ezpi can resume each other's
sessions. IDs may be a full id, an id prefix, or a file path.

Flags:
      --json            list as JSON
      --format FORMAT   export format: markdown (default) or html
      --out FILE        write the export to FILE instead of stdout
      --force           overwrite an existing session on import
  -h, --help            show this help
`

// cmdSessions is the session management command (README.md §5.1).
func cmdSessions(g globalFlags, args []string, streams Streams) error {
	if len(args) == 0 {
		fmt.Fprint(streams.Err, sessionsUsageText)
		return fmt.Errorf("%w: sessions needs a subcommand", ErrUsage)
	}
	subcommand, rest := args[0], args[1:]
	for _, arg := range rest {
		if arg == "-h" || arg == "--help" {
			fmt.Fprint(streams.Out, sessionsUsageText)
			return nil
		}
	}
	switch subcommand {
	case "list":
		return cmdSessionsList(g, rest, streams)
	case "rm":
		return cmdSessionsRm(g, rest, streams)
	case "export":
		return cmdSessionsExport(g, rest, streams)
	case "import":
		return cmdSessionsImport(g, rest, streams)
	default:
		return fmt.Errorf("%w: unknown sessions subcommand %q", ErrUsage, subcommand)
	}
}

func sessionRoots(g globalFlags) (agentDir, root string, err error) {
	agentDir, err = resolveAgentDir(g)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrConfig, err)
	}
	settings, err := loadSettings(agentDir)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrConfig, err)
	}
	root, err = resolveSessionDir(g, agentDir, settings)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrConfig, err)
	}
	return agentDir, root, nil
}

type sessionListJSON struct {
	ID           string `json:"id"`
	Cwd          string `json:"cwd"`
	Path         string `json:"path"`
	Updated      string `json:"updated"`
	Messages     int    `json:"messages"`
	Name         string `json:"name,omitempty"`
	FirstMessage string `json:"first_message,omitempty"`
}

func cmdSessionsList(g globalFlags, args []string, streams Streams) error {
	jsonOut := false
	for _, arg := range args {
		switch arg {
		case "--json":
			jsonOut = true
		default:
			return fmt.Errorf("%w: unknown sessions list flag %q", ErrUsage, arg)
		}
	}
	_, root, err := sessionRoots(g)
	if err != nil {
		return err
	}
	records, err := listSessions(root)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	if jsonOut {
		items := make([]sessionListJSON, 0, len(records))
		for _, record := range records {
			items = append(items, sessionListJSON{
				ID: record.Header.ID, Cwd: record.Header.Cwd, Path: record.Path,
				Updated:      record.ModTime.Format(time.RFC3339),
				Messages:     record.Messages,
				Name:         record.Name,
				FirstMessage: firstLine(record.FirstMessage),
			})
		}
		encoder := json.NewEncoder(streams.Out)
		encoder.SetEscapeHTML(false)
		return encoder.Encode(items)
	}
	if len(records) == 0 {
		fmt.Fprintln(streams.Out, "no sessions")
		return nil
	}
	var currentCwd string
	for _, record := range records {
		if record.Header.Cwd != currentCwd {
			currentCwd = record.Header.Cwd
			fmt.Fprintf(streams.Out, "%s\n", currentCwd)
		}
		title := record.Name
		if title == "" {
			title = firstLine(record.FirstMessage)
		}
		if title == "" {
			title = "-"
		}
		fmt.Fprintf(streams.Out, "  %s  %s  %3d msgs  %s\n",
			record.Header.ID, record.ModTime.Local().Format("2006-01-02 15:04"), record.Messages, title)
	}
	return nil
}

func cmdSessionsRm(g globalFlags, args []string, streams Streams) error {
	if len(args) != 1 {
		return fmt.Errorf("%w: sessions rm needs exactly one ID or path", ErrUsage)
	}
	_, root, err := sessionRoots(g)
	if err != nil {
		return err
	}
	path, err := findSessionRef(root, args[0])
	if err != nil {
		return err
	}
	target, err := trashSession(root, path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	fmt.Fprintf(streams.Out, "moved %s -> %s\n", path, target)
	return nil
}

// trashSession moves one session file (and its state directory, when present)
// into <root>/.trash/<--path-->/ (README.md §5.1). The session JSONL and its
// state directory are always trashed together: a resumed session without its
// context.json simply starts from the JSONL again, but leaving stale state
// behind would keep the deleted session's history on disk.
func trashSession(root, path string) (string, error) {
	// The state directory is named after the session header's ID, not after
	// the JSONL file name (which carries a timestamp prefix). The header has
	// to be read before the file moves; fall back to the old file-stem guess
	// when it cannot be read, so a damaged session still trashes what it can
	// (task 035).
	stateDir := strings.TrimSuffix(path, ".jsonl")
	if session, err := pi.ReadSession(path); err == nil {
		if id := session.Header().ID; id != "" {
			stateDir = filepath.Join(filepath.Dir(path), id)
		}
	}
	trashDir := filepath.Join(root, ".trash", filepath.Base(filepath.Dir(path)))
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(trashDir, filepath.Base(path))
	if _, err := os.Stat(target); err == nil {
		base := strings.TrimSuffix(filepath.Base(path), ".jsonl")
		target = filepath.Join(trashDir, base+"-"+time.Now().UTC().Format("20060102T150405")+".jsonl")
	}
	if err := os.Rename(path, target); err != nil {
		return "", err
	}
	if info, err := os.Stat(stateDir); err != nil || !info.IsDir() {
		return target, nil
	}
	stateTarget := filepath.Join(trashDir, filepath.Base(stateDir))
	if _, err := os.Stat(stateTarget); err == nil {
		stateTarget += "-" + time.Now().UTC().Format("20060102T150405")
	}
	if err := os.Rename(stateDir, stateTarget); err != nil {
		return target, err
	}
	return target, nil
}

func cmdSessionsExport(g globalFlags, args []string, streams Streams) error {
	var ref, format, outFile string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		switch name {
		case "format", "out":
			if !hasValue {
				if i+1 >= len(args) {
					return fmt.Errorf("%w: flag --%s needs a value", ErrUsage, name)
				}
				i++
				value = args[i]
			}
			switch name {
			case "format":
				format = value
			case "out":
				outFile = value
			}
		default:
			if strings.HasPrefix(arg, "-") {
				return fmt.Errorf("%w: unknown sessions export flag %q", ErrUsage, arg)
			}
			if ref != "" {
				return fmt.Errorf("%w: sessions export takes one ID or path", ErrUsage)
			}
			ref = arg
		}
	}
	if ref == "" {
		return fmt.Errorf("%w: sessions export needs an ID or path", ErrUsage)
	}
	if format == "" {
		format = "markdown"
	}
	if format != "markdown" && format != "html" {
		return fmt.Errorf("%w: unknown export format %q", ErrUsage, format)
	}
	_, root, err := sessionRoots(g)
	if err != nil {
		return err
	}
	path, err := findSessionRef(root, ref)
	if err != nil {
		return err
	}
	session, err := pi.ReadSession(path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	entries, err := session.PathToLeaf()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	var content string
	if format == "html" {
		content = exportHTML(session.Header(), entries)
	} else {
		content = exportMarkdown(session.Header(), entries)
	}
	content = log.RedactText(content)
	if outFile != "" {
		if err := os.WriteFile(outFile, []byte(content), 0o644); err != nil {
			return fmt.Errorf("%w: %v", ErrConfig, err)
		}
		return nil
	}
	_, err = io.WriteString(streams.Out, content)
	return err
}

func cmdSessionsImport(g globalFlags, args []string, streams Streams) error {
	var file string
	force := false
	for _, arg := range args {
		switch arg {
		case "--force":
			force = true
		default:
			if strings.HasPrefix(arg, "-") {
				return fmt.Errorf("%w: unknown sessions import flag %q", ErrUsage, arg)
			}
			if file != "" {
				return fmt.Errorf("%w: sessions import takes one file", ErrUsage)
			}
			file = arg
		}
	}
	if file == "" {
		return fmt.Errorf("%w: sessions import needs a JSONL file", ErrUsage)
	}
	session, err := pi.ReadSession(file)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	_, root, err := sessionRoots(g)
	if err != nil {
		return err
	}
	header := session.Header()
	cwd := header.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
		header.Cwd = cwd
	}
	when := time.Now()
	if parsed, err := time.Parse(time.RFC3339Nano, header.Timestamp); err == nil {
		when = parsed
	}
	targetDir := config.SessionDirForCwd(root, cwd)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	header.Version = pi.SessionVersion
	session.SetHeader(header)
	target := filepath.Join(targetDir, pi.SessionFileName(when, header.ID))
	if strings.EqualFold(target, file) {
		return fmt.Errorf("%w: %s is already in the session directory", ErrUsage, file)
	}
	if _, err := os.Stat(target); err == nil && !force {
		return fmt.Errorf("%w: %s already exists; pass --force to overwrite", ErrUsage, target)
	}
	var buffer bytes.Buffer
	if err := session.WriteJSONL(&buffer); err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	if err := os.WriteFile(target, buffer.Bytes(), 0o644); err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	fmt.Fprintln(streams.Out, target)
	return nil
}

func firstLine(text string) string {
	text = strings.TrimSpace(text)
	if index := strings.IndexByte(text, '\n'); index >= 0 {
		text = text[:index]
	}
	const maxRunes = 80
	runes := []rune(text)
	if len(runes) > maxRunes {
		text = string(runes[:maxRunes]) + "..."
	}
	return log.RedactText(text)
}

func exportMarkdown(header pi.SessionHeader, entries []*pi.Entry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Session %s\n\n", header.ID)
	fmt.Fprintf(&b, "- cwd: `%s`\n- created: %s\n\n", header.Cwd, header.Timestamp)
	for _, entry := range entries {
		switch entry.Type {
		case pi.EntryTypeMessage:
			if entry.Message == nil {
				continue
			}
			switch entry.Message.Role {
			case pi.RoleSystem:
				continue
			case pi.RoleUser:
				fmt.Fprintf(&b, "## User\n\n%s\n\n", entry.Message.TextContent())
			case pi.RoleAssistant:
				b.WriteString("## Assistant\n\n")
				for _, block := range entry.Message.Content {
					switch block.Type {
					case pi.BlockText:
						fmt.Fprintf(&b, "%s\n\n", block.Text)
					case pi.BlockThinking:
						fmt.Fprintf(&b, "> Thinking\n>\n> %s\n\n", indentText(block.Thinking, "> "))
					case pi.BlockToolCall:
						fmt.Fprintf(&b, "### Tool call: %s\n\n```json\n%s\n```\n\n", block.Name, formatArguments(block.Arguments))
					}
				}
				fmt.Fprintf(&b, "_stop reason: %s_\n\n", entry.Message.StopReason)
			case pi.RoleToolResult:
				fmt.Fprintf(&b, "### Tool result: %s\n\n```\n%s\n```\n\n", entry.Message.ToolName, entry.Message.TextContent())
			case pi.RoleCustom:
				fmt.Fprintf(&b, "> [%s] %s\n\n", entry.Message.CustomType, entry.Message.TextContent())
			}
		case pi.EntryTypeCustomMessage:
			fmt.Fprintf(&b, "> [%s] %s\n\n", entry.CustomType, entry.ContentText())
		case pi.EntryTypeCompaction:
			fmt.Fprintf(&b, "## Compaction (%d tokens)\n\n%s\n\n", entry.TokensBefore, entry.Summary)
		case pi.EntryTypeModelChange:
			fmt.Fprintf(&b, "_model: %s/%s_\n\n", entry.Provider, entry.ModelID)
		case pi.EntryTypeSessionInfo:
			fmt.Fprintf(&b, "_session renamed: %s_\n\n", entry.Name)
		}
	}
	return b.String()
}

func exportHTML(header pi.SessionHeader, entries []*pi.Entry) string {
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html><head><meta charset=\"utf-8\">\n")
	fmt.Fprintf(&b, "<title>Session %s</title>\n", html.EscapeString(header.ID))
	b.WriteString(`<style>
body { font-family: system-ui, sans-serif; max-width: 60rem; margin: 2rem auto; padding: 0 1rem; color: #222; }
section { border-left: 3px solid #ddd; padding: 0.25rem 1rem; margin: 1rem 0; }
section.user { border-color: #4a7; background: #f4fbf6; }
section.assistant { border-color: #47a; }
section.tool { border-color: #a74; background: #fbf8f4; }
section.meta { border-color: #999; color: #666; font-style: italic; }
pre { background: #f6f6f6; padding: 0.75rem; overflow-x: auto; white-space: pre-wrap; }
blockquote { color: #555; border-left: 3px solid #ccc; margin: 0.5rem 0; padding-left: 0.75rem; }
</style></head><body>
`)
	fmt.Fprintf(&b, "<h1>Session %s</h1>\n", html.EscapeString(header.ID))
	fmt.Fprintf(&b, "<p><code>%s</code><br>created %s</p>\n", html.EscapeString(header.Cwd), html.EscapeString(header.Timestamp))
	for _, entry := range entries {
		switch entry.Type {
		case pi.EntryTypeMessage:
			if entry.Message == nil {
				continue
			}
			switch entry.Message.Role {
			case pi.RoleSystem:
				continue
			case pi.RoleUser:
				fmt.Fprintf(&b, "<section class=\"user\"><h2>User</h2><p>%s</p></section>\n", html.EscapeString(entry.Message.TextContent()))
			case pi.RoleAssistant:
				b.WriteString("<section class=\"assistant\"><h2>Assistant</h2>")
				for _, block := range entry.Message.Content {
					switch block.Type {
					case pi.BlockText:
						fmt.Fprintf(&b, "<p>%s</p>\n", html.EscapeString(block.Text))
					case pi.BlockThinking:
						fmt.Fprintf(&b, "<blockquote>%s</blockquote>\n", html.EscapeString(block.Thinking))
					case pi.BlockToolCall:
						fmt.Fprintf(&b, "<h3>Tool call: %s</h3><pre>%s</pre>\n", html.EscapeString(block.Name), html.EscapeString(formatArguments(block.Arguments)))
					}
				}
				b.WriteString("</section>\n")
			case pi.RoleToolResult:
				fmt.Fprintf(&b, "<section class=\"tool\"><h3>Tool result: %s</h3><pre>%s</pre></section>\n",
					html.EscapeString(entry.Message.ToolName), html.EscapeString(entry.Message.TextContent()))
			}
		case pi.EntryTypeCustomMessage:
			fmt.Fprintf(&b, "<section class=\"meta\">[%s] %s</section>\n", html.EscapeString(entry.CustomType), html.EscapeString(entry.ContentText()))
		case pi.EntryTypeCompaction:
			fmt.Fprintf(&b, "<section class=\"meta\"><h2>Compaction</h2><p>%s</p></section>\n", html.EscapeString(entry.Summary))
		case pi.EntryTypeModelChange:
			fmt.Fprintf(&b, "<section class=\"meta\">model: %s/%s</section>\n", html.EscapeString(entry.Provider), html.EscapeString(entry.ModelID))
		}
	}
	b.WriteString("</body></html>\n")
	return b.String()
}

func formatArguments(arguments map[string]any) string {
	data, err := json.MarshalIndent(arguments, "", "  ")
	if err != nil {
		return fmt.Sprint(arguments)
	}
	return string(data)
}

func indentText(text, prefix string) string {
	return strings.ReplaceAll(text, "\n", "\n"+prefix)
}
