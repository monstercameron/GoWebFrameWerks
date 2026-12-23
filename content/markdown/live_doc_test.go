package markdown

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// liveSources are streamed in pieces by the tests of Live. Each has a place where
// added text changes what came before it.
var liveSources = append([]string{
	"text\n===\nnext\n---\n",
	"a | b\n-|-\n1 | 2\n",
	"para\n    x | y\n|-|-|\n| 1 | 2 |\n\nend\n",
	"para\n#x\n# x\n",
	"- a\n- b\n\n- loose\n\nend",
	"- a\n\n      code\n   -\n\n  b\n1. c\n2) d\n",
	"```\nopen\n``\n~~~\n",
	"a\r\nb\r\n\r\n# c\r\n\r\r\nd",
	"a\r\nb\r\nc\r\n\r\n# d\r\ne\r\n",
	"# a\n# a\n\n# a\n\ntext\n\n# a-1\n# a\n",
	"> a\nb\n> c\n\n> d\n",
}, parityCorpus...)

// checkIncremental feeds src to a liveDoc in the given pieces. After each piece
// the result must equal a full parse, and blocks called final must be the very
// nodes of the update before.
func checkIncremental(t *testing.T, src string, cuts []int) {
	t.Helper()
	d := &liveDoc{cfg: newNodesConfig(nil), ids: newIDSet(nil)}
	var final []*node
	for _, cut := range cuts {
		got, n := d.update(src[:cut])
		if want := buildNodes(src[:cut]); !slices.EqualFunc(got, want, equalNodes) {
			t.Fatalf("source %q in pieces\ngot  %s\nwant %s", src[:cut], nodesHTML(got), nodesHTML(want))
		}
		if n < len(final) || !slices.Equal(got[:len(final)], final) {
			t.Fatalf("source %q: a final block changed or was built again", src[:cut])
		}
		final = slices.Clone(got[:n])
	}
}

func TestLiveDocMatchesFullParse(t *testing.T) {
	for _, src := range liveSources {
		var each []int
		for i := range len(src) + 1 {
			each = append(each, i)
			checkIncremental(t, src, []int{i, len(src)})
		}
		checkIncremental(t, src, each)
	}
}

func TestLiveDocStartsAgainWhenTextIsNotAppended(t *testing.T) {
	d := &liveDoc{cfg: newNodesConfig(nil), ids: newIDSet(nil)}
	d.update("# a\n\nb\n\nc\n\nd")
	for _, src := range []string{"# a\n\nB\n\nc\n\nd", "# a", "", "# a\n\n# a"} {
		got, _ := d.update(src)
		if want := buildNodes(src); !slices.EqualFunc(got, want, equalNodes) {
			t.Fatalf("source %q: got %s, want %s", src, nodesHTML(got), nodesHTML(want))
		}
	}
}

// listIDs returns the ids of a liveList with the HTML of each node.
func listIDs(l *liveList) map[string]uint64 {
	m := make(map[string]uint64)
	for _, it := range l.rows.PeekAll() {
		m[nodesHTML([]*node{it.n})] = it.id
	}
	return m
}

func TestLiveListKeepsIDs(t *testing.T) {
	tests := []struct {
		name         string
		before       string
		beforeFinal  int
		after        string
		keep, change []string // HTML of nodes in the after list
	}{
		{"growing paragraph", "a\n\nb", 1, "a\n\nbc\n\nd", []string{"<p>a</p>", "<p>bc</p>"}, []string{"<p>d</p>"}},
		{"paragraph becomes a heading", "a\n\nb", 1, "a\n\nb\n---", []string{"<p>a</p>"},
			[]string{`<h2 id="b"><a href="#b">b</a></h2>`}},
		{"edit in the middle", "a\n\nb\n\nc\n\nd", 3, "a\n\nx\n\ny\n\nc\n\nd", []string{"<p>a</p>", "<p>c</p>", "<p>d</p>"},
			[]string{"<p>x</p>", "<p>y</p>"}},
		{"static block that changes after all", "a\n\nb", 2, "a\n\nc", []string{"<p>a</p>"}, []string{"<p>c</p>"}},
		{"removed block", "a\n\nb\n\nc", 0, "a\n\nc", []string{"<p>a</p>", "<p>c</p>"}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l := newLiveList()
			l.set(buildNodes(tc.before), tc.beforeFinal)
			var old []uint64
			for _, id := range listIDs(l) {
				old = append(old, id)
			}
			l.set(buildNodes(tc.after), 0)
			got := listIDs(l)
			if len(got) != len(tc.keep)+len(tc.change) {
				t.Fatalf("got nodes %v", got)
			}
			for _, k := range tc.keep {
				if !slices.Contains(old, got[k]) {
					t.Errorf("%s got a new id", k)
				}
			}
			for _, k := range tc.change {
				if got[k] == 0 || slices.Contains(old, got[k]) {
					t.Errorf("%s: got id %d, want a new one", k, got[k])
				}
			}
		})
	}
}

// TestLiveDocLongStreamStaysCheap streams a long document in small pieces and
// counts the bytes that are parsed, which must not grow with the square of its
// length.
func TestLiveDocLongStreamStaysCheap(t *testing.T) {
	src := strings.Repeat("# Title\n\nSome *text* with a [link](/x).\n\n- a\n- b\n\n", 4000)
	d := &liveDoc{cfg: newNodesConfig(nil), ids: newIDSet(nil)}
	parsed := 0
	start := time.Now()
	for i := 0; i < len(src); i += 40 {
		d.update(src[:i])
		parsed += len(src[d.off:i])
	}
	t.Logf("%d bytes in %v, %d bytes parsed", len(src), time.Since(start), parsed)
	if parsed > 5*len(src) {
		t.Fatalf("parsed %d bytes for a source of %d", parsed, len(src))
	}
}
