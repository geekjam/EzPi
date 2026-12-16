package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/config"
	"github.com/geekjam/ezpi/internal/ext"
	"github.com/geekjam/ezpi/internal/keymap"
	"github.com/geekjam/ezpi/internal/prompt"
	"github.com/geekjam/ezpi/internal/tui"
	"github.com/geekjam/ezpi/internal/tui/render"
)

// extEnv is what the interface layer hands the extension host: the component
// presenter plus the theme and keymap helpers behind the `pi.ui` facade. A nil
// env means the run has no interface, so extensions are not started at all
// (README.md §7.2).
type extEnv struct {
	UI       ext.UI
	Notify   func(text string)
	Keys     func(action string) []string
	Style    func(role, text string) string
	Bold     func(text string) string
	Markdown func(text string, width int) []string
	Size     func() (width, height int)
	Log      func(level, message string)
}

// presenter adapts the TUI's component bridge to the extension host's UI
// interface; the callback signatures are identical by design.
type presenter struct {
	components *tui.Components
}

func (p *presenter) RunComponent(ctx context.Context, spec ext.ComponentSpec) error {
	return p.components.Run(ctx, tui.ComponentSpec{
		Title:     spec.Title,
		Attention: spec.Attention,
		Render:    spec.Render,
		OnKey:     spec.OnKey,
		OnPaste:   spec.OnPaste,
	})
}

// extensionLog appends one line to <agent-dir>/extensions.log. Extension logs
// must never interleave with the transcript, so they go to a file.
func extensionLog(agentDir string) func(level, message string) {
	return func(level, message string) {
		path := filepath.Join(agentDir, "extensions.log")
		file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		defer file.Close()
		_, _ = fmt.Fprintf(file, "%s %-5s %s\n", time.Now().Format(time.RFC3339), level, message)
	}
}

// startExtensions loads the built-in and user extensions for one interactive
// run. Failures to load a single extension become warnings; a host that cannot
// start at all is reported the same way, because extensions must never keep a
// session from running (Standards.md §6.1).
func startExtensions(cfg *config.EzpiConfig, env *extEnv, opts ext.Options) (*ext.Host, []string, error) {
	if env != nil {
		opts.UI = env.UI
		opts.Notify = env.Notify
		opts.Keys = env.Keys
		opts.Style = env.Style
		opts.Bold = env.Bold
		opts.Markdown = env.Markdown
		opts.Size = env.Size
		opts.Log = env.Log
	}
	opts.Disabled = append(opts.Disabled, cfg.Extensions.Disabled...)
	if opts.Timeout <= 0 {
		opts.Timeout = time.Duration(cfg.Extensions.TimeoutS) * time.Second
	}
	if opts.Config == nil {
		opts.Config = cfg.Extensions.Config
	}
	host, err := ext.New(opts)
	if err != nil {
		return nil, nil, err
	}
	return host, host.Warnings(), nil
}

// styleFor resolves the theme helpers for the extension host. The theme is
// re-read on every call so /theme and /settings apply to subsequent frames.
func styleFor(h *tuiHost) func(role, text string) string {
	return func(role, text string) string {
		if h.theme == nil {
			return text
		}
		return h.theme.Fg(role, text)
	}
}

func boldFor(h *tuiHost) func(text string) string {
	return func(text string) string {
		if h.theme == nil {
			return text
		}
		return h.theme.Style("text").Bold(true).Render(text)
	}
}

func markdownFor(h *tuiHost) func(text string, width int) []string {
	return func(text string, width int) []string {
		var theme render.Colors
		if h.theme != nil {
			theme = h.theme
		}
		return strings.Split(render.Markdown(theme, text, width), "\n")
	}
}

func keysFor(h *tuiHost) func(action string) []string {
	return func(action string) []string {
		if h.keys == nil {
			return nil
		}
		return h.keys.Keys(keymap.Action(action))
	}
}

// sizeFor reports the terminal size the component overlay will be drawn in.
func sizeFor(h *tuiHost) func() (int, int) {
	return func() (int, int) {
		width, height, err := terminalSize()
		if err != nil {
			return 80, 24
		}
		return width, height
	}
}

// extensionHooks keeps a nil host out of the agent: a run without extensions
// must not pay for hook plumbing.
func extensionHooks(host *ext.Host) agent.ExtensionHooks {
	if host == nil {
		return nil
	}
	return host
}

// promptExtensionLines lists the enabled extension tools that declared a
// prompt snippet, in registration order (prompt.toolsNote).
func promptExtensionLines(host *ext.Host) []prompt.ToolLine {
	if host == nil {
		return nil
	}
	snippets := host.PromptSnippets()
	var lines []prompt.ToolLine
	for _, name := range host.ToolNames() {
		if snippet := snippets[name]; snippet != "" {
			lines = append(lines, prompt.ToolLine{Name: name, Snippet: snippet})
		}
	}
	return lines
}

// extEnv describes the interface layer to the extension host. The theme and
// keymap are read through the host, so /theme and /reload apply to the next
// component frame.
func (h *tuiHost) extEnv() *extEnv {
	return &extEnv{
		UI:       &presenter{components: h.components},
		Notify:   h.components.Notify,
		Keys:     keysFor(h),
		Style:    styleFor(h),
		Bold:     boldFor(h),
		Markdown: markdownFor(h),
		Size:     sizeFor(h),
		Log:      extensionLog(h.agentDir),
	}
}
