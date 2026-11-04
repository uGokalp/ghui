package main

import (
	"strings"

	"github.com/egoist/mygo/ui/editor"
)

// withoutWhitespace is a patch as git diff -w shows it: a run of deleted
// lines followed by as many added ones, each the same but for whitespace,
// becomes unchanged lines, and hunks left with no change go.
func withoutWhitespace(p editor.FilePatch) editor.FilePatch {
	out := p
	out.Hunks = nil
	for _, h := range p.Hunks {
		lines := squashWhitespaceRuns(h.Lines)
		if !hasChange(lines) {
			continue
		}
		h.Lines = lines
		out.Hunks = append(out.Hunks, h)
	}
	return out
}

func squashWhitespaceRuns(lines []string) []string {
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		dels := runOf(lines, i, '-')
		adds := runOf(lines, i+dels, '+')
		if dels == 0 {
			out = append(out, lines[i])
			i++
			continue
		}
		if dels == adds && sameButWhitespace(lines[i:i+dels], lines[i+dels:i+dels+adds]) {
			for _, l := range lines[i+dels : i+dels+adds] {
				if l[0] == '\\' {
					out = append(out, l)
				} else {
					out = append(out, " "+l[1:])
				}
			}
		} else {
			out = append(out, lines[i:i+dels+adds]...)
		}
		i += dels + adds
	}
	return out
}

// runOf counts the lines from i starting with mark, with the "\ No newline"
// notes among them.
func runOf(lines []string, i int, mark byte) int {
	n := 0
	for i+n < len(lines) && lines[i+n] != "" && (lines[i+n][0] == mark || lines[i+n][0] == '\\' && n > 0) {
		n++
	}
	return n
}

func sameButWhitespace(dels, adds []string) bool {
	for k := range dels {
		if dels[k][0] == '\\' || adds[k][0] == '\\' {
			if dels[k][0] != adds[k][0] {
				return false
			}
			continue
		}
		if strings.Join(strings.Fields(dels[k][1:]), "") != strings.Join(strings.Fields(adds[k][1:]), "") {
			return false
		}
	}
	return true
}

func hasChange(lines []string) bool {
	for _, l := range lines {
		if l != "" && (l[0] == '+' || l[0] == '-') {
			return true
		}
	}
	return false
}
