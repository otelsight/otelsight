package snapshot

import (
	"fmt"
	"slices"
	"strings"
)

// context is how many unchanged lines surround each hunk.
const context = 3

// maxCells bounds the LCS table. Past it the changed middle is shown as one
// replace hunk: still a correct diff, just not a minimal one.
var maxCells = 16_000_000

type op struct {
	kind byte // ' ', '-', '+'
	text string
	a, b int // 0-based line numbers in a and b before this op
}

// Unified renders a unified diff from a to b, with file headers.
func Unified(nameA, nameB, a, b string) string {
	if a == b {
		return ""
	}
	al, bl := splitLines(a), splitLines(b)
	ops := script(al, bl)
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", nameA, nameB)
	for _, h := range hunks(ops) {
		writeHunk(&sb, ops[h[0]:h[1]])
	}
	return sb.String()
}

func splitLines(s string) []string {
	l := strings.SplitAfter(s, "\n")
	if l[len(l)-1] == "" {
		l = l[:len(l)-1]
	}
	return l
}

// script is the edit script from a to b: common prefix and suffix, LCS in between.
func script(a, b []string) []op {
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	var ops []op
	for i := 0; i < p; i++ {
		ops = append(ops, op{' ', a[i], i, i})
	}
	am, bm := a[p:len(a)-s], b[p:len(b)-s]
	ops = append(ops, middle(am, bm, p, p)...)
	for i := 0; i < s; i++ {
		ai, bi := len(a)-s+i, len(b)-s+i
		ops = append(ops, op{' ', a[ai], ai, bi})
	}
	return ops
}

func middle(a, b []string, offA, offB int) []op {
	var ops []op
	if len(a)*len(b) > maxCells {
		for i, l := range a {
			ops = append(ops, op{'-', l, offA + i, offB})
		}
		for j, l := range b {
			ops = append(ops, op{'+', l, offA + len(a), offB + j})
		}
		return ops
	}
	// lcs[i][j] is the LCS length of a[i:] and b[j:].
	lcs := make([][]int32, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int32, len(b)+1)
	}
	for i, v := range slices.Backward(a) {
		for j := len(b) - 1; j >= 0; j-- {
			if v == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			ops = append(ops, op{' ', a[i], offA + i, offB + j})
			i++
			j++
		case i < len(a) && (j == len(b) || lcs[i+1][j] >= lcs[i][j+1]):
			ops = append(ops, op{'-', a[i], offA + i, offB + j}) // deletions first
			i++
		default:
			ops = append(ops, op{'+', b[j], offA + i, offB + j})
			j++
		}
	}
	return ops
}

// hunks groups changed ops with their context into [start, end) ranges.
func hunks(ops []op) [][2]int {
	var out [][2]int
	for i := 0; i < len(ops); i++ {
		if ops[i].kind == ' ' {
			continue
		}
		start := max(i-context, 0)
		end := i
		// extend while the next change is within 2*context unchanged lines
		for j := i; j < len(ops); j++ {
			if ops[j].kind != ' ' {
				end = j
			} else if j-end > 2*context {
				break
			}
		}
		// Changes closer than 2*context lines share a hunk, so hunks never overlap.
		stop := min(end+context+1, len(ops))
		out = append(out, [2]int{start, stop})
		i = stop - 1
	}
	return out
}

func writeHunk(sb *strings.Builder, ops []op) {
	aLen, bLen := 0, 0
	for _, o := range ops {
		if o.kind != '+' {
			aLen++
		}
		if o.kind != '-' {
			bLen++
		}
	}
	fmt.Fprintf(sb, "@@ -%s +%s @@\n", rng(ops[0].a, aLen), rng(ops[0].b, bLen))
	for _, o := range ops {
		sb.WriteByte(o.kind)
		sb.WriteString(o.text)
		if !strings.HasSuffix(o.text, "\n") {
			sb.WriteString("\n\\ No newline at end of file\n")
		}
	}
}

func rng(start, n int) string {
	if n == 0 {
		return fmt.Sprintf("%d,0", start)
	}
	if n == 1 {
		return fmt.Sprintf("%d", start+1)
	}
	return fmt.Sprintf("%d,%d", start+1, n)
}
