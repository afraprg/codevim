// Package clipboard integrates with the system clipboard using the platform
// tools (pbcopy/pbpaste, wl-copy/wl-paste, xclip, xsel, clip.exe/PowerShell),
// falls back to OSC 52 for writing over SSH, and always keeps an internal
// copy so copy/paste works even with no clipboard available.
package clipboard

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type tool struct {
	copy  []string
	paste []string
}

// Clipboard is a system clipboard with an internal fallback.
type Clipboard struct {
	tool     *tool
	osc52    func(text string) // writes via the terminal (may be nil)
	internal string
	linewise bool
	timeout  time.Duration
}

// New detects the available clipboard tool. osc52 is used to set the
// clipboard through the terminal when no tool is available (SSH sessions).
func New(osc52 func(string)) *Clipboard {
	return &Clipboard{tool: detect(), osc52: osc52, timeout: 1500 * time.Millisecond}
}

// NewInternal returns a clipboard that never touches the system (tests).
func NewInternal() *Clipboard { return &Clipboard{timeout: time.Second} }

func has(name string) bool { _, err := exec.LookPath(name); return err == nil }

func detect() *tool {
	if os.Getenv("CODEVIM_NO_SYSTEM_CLIPBOARD") != "" {
		return nil
	}
	switch runtime.GOOS {
	case "darwin":
		if has("pbcopy") && has("pbpaste") {
			return &tool{copy: []string{"pbcopy"}, paste: []string{"pbpaste"}}
		}
	case "windows":
		return &tool{
			copy:  []string{"clip.exe"},
			paste: []string{"powershell.exe", "-NoProfile", "-Command", "Get-Clipboard -Raw"},
		}
	default:
		if os.Getenv("WAYLAND_DISPLAY") != "" && has("wl-copy") && has("wl-paste") {
			return &tool{copy: []string{"wl-copy"}, paste: []string{"wl-paste", "--no-newline"}}
		}
		if os.Getenv("DISPLAY") != "" {
			if has("xclip") {
				return &tool{copy: []string{"xclip", "-selection", "clipboard", "-in"}, paste: []string{"xclip", "-selection", "clipboard", "-out"}}
			}
			if has("xsel") {
				return &tool{copy: []string{"xsel", "--clipboard", "--input"}, paste: []string{"xsel", "--clipboard", "--output"}}
			}
		}
		// WSL: use the Windows clipboard.
		if has("clip.exe") && has("powershell.exe") {
			return &tool{copy: []string{"clip.exe"}, paste: []string{"powershell.exe", "-NoProfile", "-Command", "Get-Clipboard -Raw"}}
		}
	}
	return nil
}

// Backend describes the active mechanism (for the status bar / diagnostics).
func (c *Clipboard) Backend() string {
	switch {
	case c.tool != nil:
		return c.tool.copy[0]
	case c.osc52 != nil:
		return "osc52"
	}
	return "internal"
}

// Copy stores text. linewise marks whole-line copies (pasted above the line).
func (c *Clipboard) Copy(text string, linewise bool) {
	c.internal, c.linewise = text, linewise
	if c.tool != nil {
		ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, c.tool.copy[0], c.tool.copy[1:]...)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err == nil {
			return
		}
	}
	if c.osc52 != nil {
		c.osc52(text)
	}
}

// Paste returns the clipboard text and whether it is a linewise copy.
func (c *Clipboard) Paste() (string, bool) {
	if c.tool != nil {
		ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, c.tool.paste[0], c.tool.paste[1:]...)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err == nil {
			text := strings.ReplaceAll(out.String(), "\r\n", "\n")
			if runtime.GOOS == "windows" || strings.HasSuffix(c.tool.paste[0], ".exe") {
				// Get-Clipboard -Raw appends a newline.
				if !strings.HasSuffix(c.internal, "\n") {
					text = strings.TrimSuffix(text, "\n")
				}
			}
			if text == c.internal {
				return text, c.linewise
			}
			return text, false
		}
	}
	return c.internal, c.linewise
}
