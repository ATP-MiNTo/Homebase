package autostart

import (
	"strings"
)

// Label is the LaunchAgent label and the base of its file name.
const Label = "io.github.atp-minto.homebase"

// RunValueName is the name of the Run key value on Windows.
const RunValueName = "HomeBase"

// DesktopFileName is the autostart entry's file name on Linux.
const DesktopFileName = "homebase.desktop"

// RenderPlist returns the macOS LaunchAgent for item: it runs once at login and is not restarted.
// A non-empty item.Path becomes the agent's PATH.
func RenderPlist(item Item) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n<dict>\n")
	b.WriteString("\t<key>Label</key>\n\t<string>" + xmlEscape(Label) + "</string>\n")
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	for _, a := range append([]string{item.Program}, item.Args...) {
		b.WriteString("\t\t<string>" + xmlEscape(a) + "</string>\n")
	}
	b.WriteString("\t</array>\n")
	if item.Path != "" {
		b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n")
		b.WriteString("\t\t<key>PATH</key>\n\t\t<string>" + xmlEscape(item.Path) + "</string>\n")
		b.WriteString("\t</dict>\n")
	}
	b.WriteString("\t<key>RunAtLoad</key>\n\t<true/>\n")
	b.WriteString("</dict>\n</plist>\n")
	return b.String()
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
}

// RenderDesktop returns the XDG autostart entry for item.
func RenderDesktop(item Item) string {
	args := make([]string, 0, len(item.Args)+1)
	for _, a := range append([]string{item.Program}, item.Args...) {
		args = append(args, desktopExecArg(a))
	}
	return "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=HomeBase\n" +
		"Exec=" + strings.Join(args, " ") + "\n" +
		"X-GNOME-Autostart-enabled=true\n" +
		"NoDisplay=true\n"
}

// desktopExecArg quotes one argument of an Exec key as the Desktop Entry specification says. An
// argument with a reserved character is put in double quotes, and inside them the characters
// " ` $ and \ get a backslash. A literal % is doubled, because % starts a field code. The
// specification applies the string escape rule first, so each backslash is doubled again in the
// file.
func desktopExecArg(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	if s == "" {
		return `""`
	}
	if !strings.ContainsAny(s, " \t\n\"'\\><~|&;$*?#()`") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '`', '$':
			b.WriteString(`\\`)
			b.WriteRune(r)
		case '\\':
			b.WriteString(`\\\\`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// RenderRunValue returns the command line stored in the Windows Run key for item.
func RenderRunValue(item Item) string {
	args := make([]string, 0, len(item.Args)+1)
	for _, a := range append([]string{item.Program}, item.Args...) {
		args = append(args, EscapeWindowsArg(a))
	}
	return strings.Join(args, " ")
}

// EscapeWindowsArg quotes s so that Windows' command line parsing (CommandLineToArgvW and the C
// runtime) reads it back as one argument. It does what syscall.EscapeArg does: an empty string
// becomes "", a string with a space or a tab is put in double quotes, and a double quote or the
// backslashes before one get a backslash.
func EscapeWindowsArg(s string) string {
	if s == "" {
		return `""`
	}
	needsBackslash := strings.ContainsAny(s, `"\`)
	hasSpace := strings.ContainsAny(s, " \t")
	if !needsBackslash && !hasSpace {
		return s
	}
	if !needsBackslash {
		return `"` + s + `"`
	}
	var b strings.Builder
	if hasSpace {
		b.WriteByte('"')
	}
	slashes := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		default:
			slashes = 0
		case '\\':
			slashes++
		case '"':
			for ; slashes > 0; slashes-- {
				b.WriteByte('\\')
			}
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	if hasSpace {
		for ; slashes > 0; slashes-- {
			b.WriteByte('\\')
		}
		b.WriteByte('"')
	}
	return b.String()
}
