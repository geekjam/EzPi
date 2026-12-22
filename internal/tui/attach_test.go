package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/geekjam/ezpi/internal/agent"
	"github.com/geekjam/ezpi/internal/keymap"
)

func TestSubmitExpandsAttachedPrompt(t *testing.T) {
	host := &stubHost{
		attach: Attached{
			Text:   "look <file name=\"/tmp/a.png\"></file>",
			Images: []agent.Image{{Data: "AAAA", MimeType: "image/png"}},
		},
	}
	app := New(Options{Host: host, Theme: testTheme(t)})
	app.editor.SetText("look @/tmp/a.png")
	cmd := app.submit()
	if cmd == nil {
		t.Fatal("submit with @path must return an expansion command")
	}
	// The editor is not cleared until the expansion succeeds.
	if got := app.editor.Text(); got != "look @/tmp/a.png" {
		t.Errorf("editor text before completion = %q", got)
	}
	msg, ok := cmd().(attachReadyMsg)
	if !ok {
		t.Fatalf("expansion returned %T", msg)
	}
	if host.attachCalls != 1 || host.attachInput != "look @/tmp/a.png" {
		t.Fatalf("Attach calls = %d, input = %q", host.attachCalls, host.attachInput)
	}
	if msg.text != host.attach.Text || len(msg.images) != 1 || msg.raw != "look @/tmp/a.png" {
		t.Fatalf("attachReadyMsg = %+v", msg)
	}
}

func TestAttachFailureKeepsEditorText(t *testing.T) {
	host := &stubHost{attachErr: errors.New("file not found: /nope")}
	app := New(Options{Host: host, Theme: testTheme(t)})
	app.editor.SetText("see @/nope")
	cmd := app.submit()
	if cmd == nil {
		t.Fatal("submit must return an expansion command")
	}
	app.Update(cmd())
	if got := app.editor.Text(); got != "see @/nope" {
		t.Errorf("editor text after failure = %q", got)
	}
	last := app.transcript.Entry(app.transcript.Len() - 1)
	if last == nil || !strings.Contains(last.Text, "/nope") {
		t.Errorf("last transcript entry = %+v; want the attach error", last)
	}
}

func TestAttachReadyRunsWithImages(t *testing.T) {
	runner := &stubRunner{ran: make(chan struct{}, 1)}
	app := New(Options{Host: &stubHost{}, Theme: testTheme(t)})
	app.runner = runner
	app.editor.SetText("look @a.png")
	app.Update(attachReadyMsg{
		text:   "look <file></file>",
		images: []agent.Image{{Data: "AAAA", MimeType: "image/png"}},
		raw:    "look @a.png",
		shared: false,
	})
	// startRun launches the runner in a goroutine; wait for the call to land.
	select {
	case <-runner.ran:
	case <-time.After(2 * time.Second):
		t.Fatal("RunWithImages was not called")
	}
	if got := app.editor.Text(); got != "" {
		t.Errorf("editor text after success = %q", got)
	}
	prompt, images := runner.lastRun()
	if prompt != "look <file></file>" || len(images) != 1 {
		t.Errorf("runner got prompt %q, %d images", prompt, len(images))
	}
}

func TestSubmitWithoutAtPathRunsDirectly(t *testing.T) {
	host := &stubHost{}
	app := New(Options{Host: host, Theme: testTheme(t)})
	app.editor.SetText("plain prompt")
	if cmd := app.submit(); cmd != nil {
		if _, isMsg := cmd().(attachReadyMsg); isMsg {
			t.Fatal("a prompt without @paths must not call Attach")
		}
	}
	if host.attachCalls != 0 {
		t.Errorf("Attach called %d times", host.attachCalls)
	}
}

func TestSubmitSharedPromptAttachesCombinedText(t *testing.T) {
	host := &stubHost{attach: Attached{Text: "shared+bash look <file></file>"}}
	app := New(Options{Host: host, Theme: testTheme(t)})
	app.pendingShare = "$ ls\nfile.txt\n\n"
	app.editor.SetText("look @a.png")
	cmd := app.submit()
	if cmd == nil {
		t.Fatal("submit must return an expansion command")
	}
	msg := cmd().(attachReadyMsg)
	if host.attachInput != "$ ls\nfile.txt\n\nlook @a.png" {
		t.Errorf("Attach input = %q", host.attachInput)
	}
	if !msg.shared || msg.raw != "look @a.png" {
		t.Errorf("attachReadyMsg = %+v", msg)
	}
}

func TestSubmitSharedPromptFailureKeepsShare(t *testing.T) {
	host := &stubHost{attachErr: errors.New("boom")}
	app := New(Options{Host: host, Theme: testTheme(t)})
	app.pendingShare = "$ ls\nfile.txt\n\n"
	app.editor.SetText("look @a.png")
	cmd := app.submit()
	app.Update(cmd())
	if app.pendingShare == "" {
		t.Error("pendingShare must survive a failed expansion")
	}
	if got := app.editor.Text(); got != "look @a.png" {
		t.Errorf("editor text = %q", got)
	}
}

func TestClipboardImageInsertsAtPath(t *testing.T) {
	host := &stubHost{clipboard: "C:/Temp/ezpi-clipboard-abc.png"}
	app := New(Options{Host: host, Theme: testTheme(t)})
	app.editor.SetText("describe ")
	app.editor.MoveLineEnd()
	cmd := app.pasteImage()
	if cmd == nil {
		t.Fatal("pasteImage must return a command")
	}
	app.Update(cmd())
	if got := app.editor.Text(); got != "describe @C:/Temp/ezpi-clipboard-abc.png " {
		t.Errorf("editor text = %q", got)
	}
}

func TestClipboardImageQuotesPathsWithSpaces(t *testing.T) {
	host := &stubHost{clipboard: "C:/Temp dir/shot.png"}
	app := New(Options{Host: host, Theme: testTheme(t)})
	app.Update(app.pasteImage()())
	if got := app.editor.Text(); got != `@"C:/Temp dir/shot.png" ` {
		t.Errorf("editor text = %q", got)
	}
}

func TestClipboardImageEmptyIsNoop(t *testing.T) {
	host := &stubHost{}
	app := New(Options{Host: host, Theme: testTheme(t)})
	app.editor.SetText("keep")
	app.Update(app.pasteImage()())
	if got := app.editor.Text(); got != "keep" {
		t.Errorf("editor text = %q", got)
	}
}

func TestPasteImageKeyDispatches(t *testing.T) {
	host := &stubHost{clipboard: "C:/Temp/x.png"}
	app := New(Options{Host: host, Theme: testTheme(t)})
	app.keys = keymap.New(keymap.Defaults("linux"), nil)
	cmd := app.handleKey(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("ctrl+v with a pasteImage binding must return a command")
	}
	if _, ok := cmd().(clipboardImageMsg); !ok {
		t.Fatalf("ctrl+v returned %T", cmd())
	}
}
