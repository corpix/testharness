package testharness

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/fatih/color"
	"github.com/mattn/go-isatty"
)

func printResult(w io.Writer, label, name string, elapsed time.Duration, detail string) error {
	attr := color.FgGreen
	switch label {
	case "FAIL":
		attr = color.FgRed
	case "SKIP":
		attr = color.FgYellow
	}
	style := color.New(attr)
	style.DisableColor()
	if file, ok := w.(interface{ Fd() uintptr }); ok && os.Getenv("NO_COLOR") == "" &&
		(isatty.IsTerminal(file.Fd()) || isatty.IsCygwinTerminal(file.Fd())) {
		style.EnableColor()
	}
	if detail != "" {
		detail = "\n  " + strings.ReplaceAll(detail, "\n", "\n  ")
	}
	duration := elapsed.Round(time.Millisecond)
	_, err := fmt.Fprintf(w, "%s %s (%s)%s\n", style.Sprint(label), printable(name), duration, printable(detail))
	return err
}

// consoleText only transforms the displayed copy of script data.
type consoleText struct{ io.Writer }

func (w consoleText) Write(p []byte) (int, error) {
	text := printable(string(p))
	n, err := io.WriteString(w.Writer, text)
	if err != nil {
		return 0, err
	}
	if n != len(text) {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}

func printable(text string) string {
	var out strings.Builder
	for _, r := range text {
		if (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) && r != '\n' && r != '\t' {
			quoted := strconv.QuoteRuneToASCII(r)
			out.WriteString(quoted[1 : len(quoted)-1])
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}
