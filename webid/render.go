package main

import (
	"fmt"
	"io"
	"strings"
	"unicode"
)

// Style is the parameter list of an ANSI SGR sequence.
type Style string

const (
	StyleNone   Style = ""
	StyleTitle  Style = "1;36"
	StyleLabel  Style = "36"
	StyleStrong Style = "1"
	StyleGood   Style = "1;32"
	StyleWarn   Style = "1;33"
	StyleBad    Style = "1;31"
	StyleDim    Style = "2"
	styleBorder Style = "90"
)

// Cell is one table cell. A newline in Text starts a new line in the cell.
type Cell struct {
	Text  string
	Style Style
}

type Row []Cell

// Printer draws tables exactly Width columns wide.
type Printer struct {
	Out   io.Writer
	Width int
	Color bool
}

// Table prints one titled box. Long values wrap and are never cut. Text is
// cleaned here, so nothing a site sends can reach the terminal as an escape.
func (p Printer) Table(title string, rows []Row) {
	if len(rows) == 0 {
		return
	}
	widths := p.columnWidths(rows)
	fmt.Fprintln(p.Out, p.border('╭', '┬', '╮', widths, title))
	for _, row := range rows {
		cells := make([][]string, len(row))
		height := 0
		for i, cell := range row {
			for _, line := range strings.Split(cell.Text, "\n") {
				cells[i] = append(cells[i], wrap(clean(line), widths[i])...)
			}
			height = max(height, len(cells[i]))
		}
		for n := range height {
			var line strings.Builder
			for i, cell := range row {
				text := ""
				if n < len(cells[i]) {
					text = cells[i][n]
				}
				line.WriteString(p.paint("│", styleBorder) + " " + p.paint(text, cell.Style))
				line.WriteString(strings.Repeat(" ", widths[i]-textWidth(text)+1))
			}
			fmt.Fprintln(p.Out, line.String()+p.paint("│", styleBorder))
		}
	}
	fmt.Fprintln(p.Out, p.border('╰', '┴', '╯', widths, ""))
}

// columnWidths gives each column its natural width up to a cap, and the last
// column whatever is left.
func (p Printer) columnWidths(rows []Row) []int {
	widths := make([]int, len(rows[0]))
	available := p.Width - 3*len(widths) - 1
	last := len(widths) - 1
	limit := min(30, available/len(widths))
	left := available
	for i := range last {
		for _, row := range rows {
			for _, line := range strings.Split(row[i].Text, "\n") {
				widths[i] = max(widths[i], min(limit, textWidth(clean(line))))
			}
		}
		left -= widths[i]
	}
	widths[last] = left
	return widths
}

func (p Printer) border(left, middle, right rune, widths []int, title string) string {
	line := []rune{left}
	for i, width := range widths {
		if i > 0 {
			line = append(line, middle)
		}
		line = append(line, []rune(strings.Repeat("─", width+2))...)
	}
	line = append(line, right)
	if title == "" {
		return p.paint(string(line), styleBorder)
	}
	title = " " + title + " "
	return p.paint(string(line[:2]), styleBorder) + p.paint(title, StyleTitle) +
		p.paint(string(line[2+textWidth(title):]), styleBorder)
}

func (p Printer) paint(text string, style Style) string {
	if !p.Color || style == StyleNone || text == "" {
		return text
	}
	return "\x1b[" + string(style) + "m" + text + "\x1b[0m"
}

// clean replaces control characters and drops invisible format characters,
// such as bidirectional overrides.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r):
			return ' '
		case unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, text)
}

// wrap splits text into lines of at most width columns. It breaks at a space
// when that leaves the line at least half full, so a long URL starts on the
// line of the word before it.
func wrap(text string, width int) []string {
	var lines []string
	runes := []rune(text)
	for textWidth(string(runes)) > width {
		end, used, space := 0, 0, -1
		for end < len(runes) && used+runeWidth(runes[end]) <= width {
			if runes[end] == ' ' {
				space = end
			}
			used += runeWidth(runes[end])
			end++
		}
		next := end
		if runes[end] == ' ' {
			next = end + 1
		} else if space >= end/2 {
			end, next = space, space+1
		}
		lines = append(lines, string(runes[:end]))
		runes = runes[next:]
	}
	return append(lines, string(runes))
}

func textWidth(text string) int {
	width := 0
	for _, r := range text {
		width += runeWidth(r)
	}
	return width
}

// runeWidth is the number of terminal columns r takes.
func runeWidth(r rune) int {
	switch {
	case unicode.In(r, unicode.Mn, unicode.Me):
		return 0
	case r >= 0x1100 && r <= 0x115f, r >= 0x2e80 && r <= 0xa4cf, r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff, r >= 0xfe30 && r <= 0xfe6f, r >= 0xff00 && r <= 0xff60,
		r >= 0xffe0 && r <= 0xffe6, r >= 0x1f300 && r <= 0x1faff, r >= 0x20000 && r <= 0x3fffd:
		return 2
	}
	return 1
}
