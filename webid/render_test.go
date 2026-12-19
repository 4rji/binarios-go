package main

import (
	"regexp"
	"strings"
	"testing"
)

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

func TestTableLinesShareOneWidthAndKeepEveryCharacter(t *testing.T) {
	long := strings.Repeat("abcdefghij", 20)
	var out strings.Builder
	p := Printer{Out: &out, Width: 60, Color: true}
	p.Table("HEADERS", []Row{
		{{Text: "Server"}, {Text: "nginx", Style: StyleGood}},
		{{Text: "Content-Security-Policy"}, {Text: long}},
		{{Text: "Title"}, {Text: "日本語のページ"}},
		{{Text: "Two"}, {Text: "first line\nsecond line"}},
	})
	plain := ansi.ReplaceAllString(out.String(), "")
	lines := strings.Split(strings.Trim(plain, "\n"), "\n")
	for _, line := range lines {
		if got := textWidth(line); got != 60 {
			t.Errorf("line width = %d, want 60: %q", got, line)
		}
	}
	if got := strings.Count(plain, "abcdefghij"); got < 10 {
		t.Errorf("long value was cut: %s", plain)
	}
	joined := regexp.MustCompile(`[^a-j]`).ReplaceAllString(strings.Split(strings.SplitN(plain, "Policy", 2)[1], "Title")[0], "")
	if joined != long {
		t.Errorf("wrapped value = %q, want the full value", joined)
	}
	if !strings.Contains(plain, "HEADERS") {
		t.Error("title missing")
	}
}

func TestTableWithoutColorHasNoEscapes(t *testing.T) {
	var out strings.Builder
	Printer{Out: &out, Width: 60}.Table("T", []Row{{{Text: "a", Style: StyleLabel}, {Text: "b", Style: StyleBad}}})
	if strings.Contains(out.String(), "\x1b") {
		t.Fatalf("escape in colorless output: %q", out.String())
	}
}

func TestTableNeutralizesTerminalEscapesFromTheSite(t *testing.T) {
	var out strings.Builder
	Printer{Out: &out, Width: 60}.Table("T", []Row{{{Text: "Title"}, {Text: "x\x1b]0;owned\x07‮y\x9b31m"}}})
	for _, bad := range []string{"\x1b", "\x07", "‮", "\u009b", "\x9b31m"} {
		if strings.Contains(out.String(), bad) {
			t.Errorf("output contains %q: %q", bad, out.String())
		}
	}
}

func TestTableSkipsEmptySection(t *testing.T) {
	var out strings.Builder
	Printer{Out: &out, Width: 60}.Table("COOKIES", nil)
	if out.Len() != 0 {
		t.Fatalf("printed %q", out.String())
	}
}

func TestWrapFillsTheLineBeforeALongWord(t *testing.T) {
	got := wrap("URL: https://example.test/a/long/path", 20)
	if got[0] != "URL: https://example" {
		t.Fatalf("first line = %q", got[0])
	}
	if got := wrap("several short words here", 14); got[0] != "several short" {
		t.Fatalf("first line = %q", got[0])
	}
}
