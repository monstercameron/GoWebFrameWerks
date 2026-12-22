package content

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestParseFrontmatterRejectsMalformedValues(t *testing.T) {
	cases := []struct {
		name, line, want string
	}{
		{"empty key", ": value", "empty key"},
		{"empty list item", "tags:\n-", "empty list item"},
		{"unterminated double quoted item", "tags:\n- \"a", "unterminated double-quoted string"},
		{"unterminated single quoted item", "tags:\n- 'a", "unterminated single-quoted string"},
		{"text after quoted scalar", `title: "a" junk`, "trailing content after quoted string"},
		{"text after single quoted scalar", `title: 'a' junk`, "trailing content after quoted string"},
		{"escape at end of line", `title: "a\`, "unterminated escape sequence"},
		{"unknown escape", `title: "a\q"`, `unsupported escape sequence \q`},
		{"list open only", "tags: [", "unterminated inline list"},
		{"list without closing bracket", "tags: [a", "unterminated inline list"},
		{"list open after comma", "tags: [a, ", "unterminated inline list"},
		{"text after empty list", "tags: [] junk", "trailing content after inline list"},
		{"text after list", "tags: [a] junk", "trailing content after inline list"},
		{"empty element", "tags: [a,, b]", "empty element"},
		{"missing comma", `tags: ["a" "b"]`, "expected ',' or ']'"},
		{"bad double quoted element", `tags: ["a]`, "unterminated double-quoted string"},
		{"bad single quoted element", `tags: ['a]`, "unterminated single-quoted string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields, _, err := ParseFrontmatter("---\n" + tc.line + "\n---\n")
			if err == nil {
				t.Fatalf("got fields %#v, want an error containing %q", fields, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got error %q, want it to contain %q", err, tc.want)
			}
			if code, ok := errcode.CodeOf(err); !ok || code != errcode.ContentFrontmatter {
				t.Fatalf("got code %q, want %q", code, errcode.ContentFrontmatter)
			}
		})
	}
}

func TestParseFrontmatterAcceptedValues(t *testing.T) {
	cases := []struct {
		name, line string
		want       any
	}{
		{"all escapes", `v: "a\"b\\c\nd\re\tf" # note`, "a\"b\\c\nd\re\tf"},
		{"comment after single quoted", `v: 'a' # note`, "a"},
		{"comment after quoted item", "v:\n- 'a' # note", []string{"a"}},
		{"comment after list", `v: [a, 'b', "c"] # note`, []string{"a", "b", "c"}},
		{"trailing comma", "v: [a, ]", []string{"a"}},
		{"empty list with comment", "v: [ ] # note", []string{}},
		{"key with only a comment starts a list", "v: # note\n\t-\tx", []string{"x"}},
		{"comment and blank lines", "# c\n\nv: 1", 1},
		{"impossible date stays a string", "v: 2026-13-45", "2026-13-45"},
		{"bad timestamp stays a string", "v: 2026-04-10T99:99:99Z", "2026-04-10T99:99:99Z"},
		{"hash without space is part of the value", "v: a#b", "a#b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields, _, err := ParseFrontmatter("---\n" + tc.line + "\n---\n")
			if err != nil {
				t.Fatalf("got error %v", err)
			}
			if got := fields["v"]; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestParseFrontmatterLeavesNonDelimiterDocumentsAlone(t *testing.T) {
	for _, raw := range []string{"----\ntitle: x\n----\n", "--- title\n"} {
		fields, body, err := ParseFrontmatter(raw)
		if err != nil || len(fields) != 0 || body != raw {
			t.Errorf("ParseFrontmatter(%q) = %#v, %q, %v; want no fields and the input", raw, fields, body, err)
		}
	}
}

func TestLoadersReportDecodeFailures(t *testing.T) {
	errDecode := errors.New("decode failed")
	bad := MarkdownLoader(func(map[string]any) (string, error) { return "partial", errDecode })
	if data, body, err := bad("a.md", []byte("body")); !errors.Is(err, errDecode) || data != "" || body != "" {
		t.Errorf("failing decoder: got %q, %q, %v", data, body, err)
	}
	if _, _, err := MarkdownLoader[string](nil)("a.md", nil); err == nil {
		t.Error("nil decoder: got nil error")
	}
	if _, _, err := JSONLoader[map[string]string]()("a.json", []byte("{")); err == nil {
		t.Error("truncated JSON: got nil error")
	}
}

func rawLoader(_ string, raw []byte) (string, string, error) { return string(raw), "", nil }

func TestLoadCollectionRejectsUnusableInput(t *testing.T) {
	if col, err := LoadCollection[string](nil, "", rawLoader, nil); err == nil || col != nil {
		t.Errorf("nil filesystem: got %v, %v", col, err)
	}
	if col, err := LoadCollection[string](fstest.MapFS{}, "", nil, nil); err == nil || col != nil {
		t.Errorf("nil loader: got %v, %v", col, err)
	}
	col, err := LoadCollection[string](fstest.MapFS{}, "missing", rawLoader, nil)
	if col != nil || !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "missing") {
		t.Errorf("missing directory: got %v, %v; want fs.ErrNotExist naming the directory", col, err)
	}
}

// unreadableFS lists its files but refuses to read one of them.
type unreadableFS struct {
	fstest.MapFS
	name string
}

func (f unreadableFS) ReadFile(name string) ([]byte, error) {
	if name == f.name {
		return nil, fs.ErrPermission
	}
	return f.MapFS.ReadFile(name)
}

func TestLoadCollectionFailsWholeOnAnyBadFile(t *testing.T) {
	files := fstest.MapFS{"a.txt": {Data: []byte("1")}, "b.txt": {Data: []byte("2")}}
	col, err := LoadCollection[string](unreadableFS{files, "b.txt"}, " ", rawLoader, nil)
	if col != nil || !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), "b.txt") {
		t.Errorf("unreadable file: got %v, %v", col, err)
	}

	dup := fstest.MapFS{"p/a.json": {Data: []byte("1")}, "p/a.md": {Data: []byte("2")}}
	col, err = LoadCollection[string](dup, "p", rawLoader, nil)
	if col != nil || err == nil || !strings.Contains(err.Error(), "duplicate slug a (already loaded from p/a.json)") {
		t.Errorf("duplicate slug: got %v, %v", col, err)
	}
}

func TestLoadCollectionSkipsHiddenFiles(t *testing.T) {
	files := fstest.MapFS{"a.txt": {Data: []byte("1")}, ".DS_Store": {Data: []byte("x")}}
	col, err := LoadCollection[string](files, "", rawLoader, nil)
	if err != nil {
		t.Fatalf("got error %v", err)
	}
	if got := col.All(); len(got) != 1 || got[0].Slug != "a" {
		t.Fatalf("got entries %+v, want only a", got)
	}
}

func TestNilAndEmptyCollectionQueries(t *testing.T) {
	var nilCol *Collection[string]
	for name, c := range map[string]*Collection[string]{"nil": nilCol, "empty": {}} {
		yes := func(Entry[string]) bool { return true }
		if c.All() != nil || c.Filter(yes) != nil || c.Sorted(nil) != nil || c.Len() != 0 {
			t.Errorf("%s collection: queries returned entries", name)
		}
		if e, ok := c.Get("a"); ok || e.Slug != "" {
			t.Errorf("%s collection: Get = %+v, %v", name, e, ok)
		}
	}
}

func TestCollectionSortedIsStableAndDoesNotReorderTheCollection(t *testing.T) {
	files := fstest.MapFS{"a": {Data: []byte("2")}, "b": {Data: []byte("1")}, "c": {Data: []byte("2")}, "d": {Data: []byte("3")}}
	col, err := LoadCollection[string](files, ".", rawLoader, nil)
	if err != nil {
		t.Fatal(err)
	}
	slugs := func(es []Entry[string]) (out []string) {
		for _, e := range es {
			out = append(out, e.Slug)
		}
		return out
	}
	got := slugs(col.Sorted(func(a, b Entry[string]) bool { return a.Data < b.Data }))
	if want := []string{"b", "a", "c", "d"}; !slices.Equal(got, want) {
		t.Errorf("sorted by data: got %v, want %v", got, want)
	}
	if got, want := slugs(col.Sorted(nil)), []string{"a", "b", "c", "d"}; !slices.Equal(got, want) {
		t.Errorf("nil less: got %v, want %v", got, want)
	}
	if got, want := slugs(col.All()), []string{"a", "b", "c", "d"}; !slices.Equal(got, want) {
		t.Errorf("collection order changed: got %v, want %v", got, want)
	}
}

func TestLiveCollectionNilReceiverAndContext(t *testing.T) {
	var c *LiveCollection[string]
	c.Upsert(Entry[string]{Slug: "a"})
	c.Delete("a")
	c.Replace(nil)
	if c.Entries(rx.Untracked()) != nil {
		t.Error("nil collection returned entries")
	}
	if _, ok := c.Get(rx.Untracked(), "a"); ok {
		t.Error("nil collection found an entry")
	}
	c.StartPolling(context.Background(), time.Second, func(context.Context) ([]Entry[string], error) { return nil, nil })()

	//nolint:staticcheck // a nil context is the documented fallback under test.
	live := NewLiveCollection[string](nil, nil)
	live.Upsert(Entry[string]{Slug: "a"})
	live.Delete("zzz")
	if got := live.Entries(rx.Untracked()); len(got) != 1 || got[0].Slug != "a" {
		t.Errorf("got %+v, want only a after deleting a missing slug", got)
	}
}

func TestLiveCollectionPollingIgnoresUnusableArguments(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewLiveCollection[string](context.Background(), []Entry[string]{{Slug: "keep"}})
		calls := 0
		load := func(context.Context) ([]Entry[string], error) { calls++; return nil, nil }
		c.StartPolling(context.Background(), 0, load)()
		c.StartPolling(context.Background(), -time.Second, load)()
		c.StartPolling(context.Background(), time.Second, nil)()
		time.Sleep(time.Minute)
		if calls != 0 || len(c.Entries(rx.Untracked())) != 1 {
			t.Fatalf("calls = %d, entries = %v; want no polling", calls, c.Entries(rx.Untracked()))
		}
	})
}

func TestLiveCollectionPollingKeepsEntriesOnLoadError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewLiveCollection[string](context.Background(), []Entry[string]{{Slug: "keep"}})
		calls := 0
		//nolint:staticcheck // a nil context is the documented fallback under test.
		stop := c.StartPolling(nil, time.Second, func(context.Context) ([]Entry[string], error) {
			calls++
			return []Entry[string]{{Slug: "partial"}}, errors.New("offline")
		})
		defer stop()
		time.Sleep(3500 * time.Millisecond)
		synctest.Wait()
		if calls != 3 {
			t.Errorf("calls = %d, want 3: a failed load must not stop polling", calls)
		}
		if got := c.Entries(rx.Untracked()); len(got) != 1 || got[0].Slug != "keep" {
			t.Errorf("got %+v, want the previous entries", got)
		}
	})
}

func TestLiveCollectionPollingDiscardsLoadFinishedAfterStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		c := NewLiveCollection[string](context.Background(), []Entry[string]{{Slug: "keep"}})
		calls := 0
		// The poll context's owner, not the collection's, stops this loop.
		c.StartPolling(ctx, time.Second, func(loadCtx context.Context) ([]Entry[string], error) {
			calls++
			<-loadCtx.Done()
			return []Entry[string]{{Slug: "late"}}, nil
		})
		time.Sleep(1500 * time.Millisecond)
		synctest.Wait()
		owner.Dispose()
		if got := c.Entries(rx.Untracked()); len(got) != 1 || got[0].Slug != "keep" {
			t.Errorf("got %+v, want the late result discarded", got)
		}
		time.Sleep(time.Minute)
		if calls != 1 {
			t.Errorf("calls = %d, want 1", calls)
		}
	})
}
