package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// commandDocs are the docs whose factory commands must exist: every walkthrough and the workflows guide.
func commandDocs(t *testing.T) []string {
	t.Helper()
	docs := filepath.Join("..", "..", "docs")
	walk, err := filepath.Glob(filepath.Join(docs, "walkthroughs", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	return append(walk, filepath.Join(docs, "workflows.md"))
}

var (
	fenceRe   = regexp.MustCompile("(?ms)^\\s*```[^\\n]*\\n(.*?)^\\s*```")
	spanRe    = regexp.MustCompile("`([^`\\n]+)`")
	invokeRe  = regexp.MustCompile(`(?:^|[\s(])factory((?:[ \t]+[^\s|&;]+)+)`)
	flagStrip = regexp.MustCompile(`[\[\]]`)
)

// docCode returns the text of a markdown file's fenced blocks and inline code spans, the places a
// reader copies a command from.
func docCode(md string) []string {
	var out []string
	for _, m := range fenceRe.FindAllStringSubmatch(md, -1) {
		out = append(out, strings.Split(m[1], "\n")...)
	}
	for _, m := range spanRe.FindAllStringSubmatch(fenceRe.ReplaceAllString(md, ""), -1) {
		out = append(out, m[1])
	}
	return out
}

// badInvocations lists each `factory ...` in md that names a command or flag root does not have.
func badInvocations(root *cobra.Command, md string) []string {
	var bad []string
	for _, code := range docCode(md) {
		for _, m := range invokeRe.FindAllStringSubmatch(code, -1) {
			if p := checkInvocation(root, strings.Fields(m[1])); p != "" {
				bad = append(bad, "factory"+m[1]+": "+p)
			}
		}
	}
	return bad
}

// checkInvocation walks args down the command tree: words name subcommands until one does not, and
// every --flag or -f must exist on the command reached. The first word must be a command or a flag.
func checkInvocation(root *cobra.Command, args []string) string {
	cmd, sub := root, true
	for i, a := range args {
		a = flagStrip.ReplaceAllString(a, "")
		switch {
		case strings.HasPrefix(a, "-"):
			name := strings.TrimLeft(strings.SplitN(a, "=", 2)[0], "-")
			if name == "" || name == "help" || name == "h" {
				continue
			}
			var f bool
			if strings.HasPrefix(a, "--") {
				f = cmd.Flags().Lookup(name) != nil || cmd.InheritedFlags().Lookup(name) != nil
			} else {
				f = cmd.Flags().ShorthandLookup(name) != nil || cmd.InheritedFlags().ShorthandLookup(name) != nil
			}
			if !f {
				return "no flag " + a + " on `" + cmd.CommandPath() + "`"
			}
		case sub && !strings.HasPrefix(a, "<"):
			next, _, err := cmd.Find([]string{a})
			if err == nil && next != cmd {
				cmd = next
				continue
			}
			if i == 0 {
				return "no command " + a
			}
			sub = false // a positional argument: later words are arguments too
		default:
			sub = false
		}
	}
	return ""
}

// TestDocsNameRealCommands fails when a walkthrough or docs/workflows.md names a factory command
// or flag the binary does not have, so a guide cannot drift to commands that are gone.
func TestDocsNameRealCommands(t *testing.T) {
	if eeBuild {
		t.Skip("the docs describe the default build")
	}
	root := newRoot()
	for _, path := range commandDocs(t) {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range badInvocations(root, string(b)) {
			t.Errorf("%s: %s", path, p)
		}
	}
}

// TestBadInvocationsBites pins what the doc check catches and what it lets through.
func TestBadInvocationsBites(t *testing.T) {
	md := "Run `factory install <dir>` then:\n\n```\nfactory doctor --fix\nfactory logs <N> --repo o/n --follow\n" +
		"factory init --tier solo --yes\nfactory logs 12 -f\n```\n\nLabels like `factory:building` and `factory run --slots 2` are fine.\n"
	got := badInvocations(newRoot(), md)
	want := []string{
		"factory doctor --fix: no flag --fix on `factory doctor`",
		"factory logs <N> --repo o/n --follow: no flag --repo on `factory logs`",
		"factory install <dir>: no command install",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
