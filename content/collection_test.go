package content

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestParseFrontmatterTypesAndBody(t *testing.T) {
	raw := `---
title: "Hello, World!"
subtitle: 'It''s fast'
count: 42
ratio: 3.14
published: true
draft: false
date: 2026-04-10
timestamp: 2026-04-10T14:30:00Z
url: https://example.com/docs#intro # inline comment
tags: [go, wasm, "strict csp"]
authors:
  - Alice
  - "Bob: Writer"
---
# Heading

Body content here.
`
	fields, body, err := ParseFrontmatter(raw)
	if err != nil {
		t.Fatalf("ParseFrontmatter: %v", err)
	}
	if got := fields["title"]; got != "Hello, World!" {
		t.Errorf("title = %#v", got)
	}
	if got := fields["subtitle"]; got != "It's fast" {
		t.Errorf("subtitle = %#v", got)
	}
	if got := fields["count"]; got != 42 {
		t.Errorf("count = %#v (%T), want int 42", got, got)
	}
	if got := fields["ratio"]; got != 3.14 {
		t.Errorf("ratio = %#v (%T), want float64 3.14", got, got)
	}
	if got := fields["published"]; got != true {
		t.Errorf("published = %#v", got)
	}
	if got := fields["draft"]; got != false {
		t.Errorf("draft = %#v", got)
	}
	wantDate := time.Date(2026, 4, 10, 0, 0, 0, 0, time.UTC)
	if got, ok := fields["date"].(time.Time); !ok || !got.Equal(wantDate) {
		t.Errorf("date = %#v, want %v", fields["date"], wantDate)
	}
	wantTS := time.Date(2026, 4, 10, 14, 30, 0, 0, time.UTC)
	if got, ok := fields["timestamp"].(time.Time); !ok || !got.Equal(wantTS) {
		t.Errorf("timestamp = %#v, want %v", fields["timestamp"], wantTS)
	}
	if got := fields["url"]; got != "https://example.com/docs#intro" {
		t.Errorf("url = %#v", got)
	}
	if got, ok := fields["tags"].([]string); !ok || !slices.Equal(got, []string{"go", "wasm", "strict csp"}) {
		t.Errorf("tags = %#v", fields["tags"])
	}
	if got, ok := fields["authors"].([]string); !ok || !slices.Equal(got, []string{"Alice", "Bob: Writer"}) {
		t.Errorf("authors = %#v", fields["authors"])
	}
	if !strings.HasPrefix(body, "# Heading\n\nBody content here.") {
		t.Errorf("unexpected body = %q", body)
	}
}

func TestParseFrontmatterErrorsIncludeLineNumbers(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantLine string
	}{
		{"unterminated block", "---\ntitle: Hi\n", "line 1"},
		{"missing colon", "---\ntitle Hi\n---\n", "line 2"},
		{"orphan list item", "---\n- stray\n---\n", "line 2"},
		{"unterminated inline list", "---\ntitle: ok\ntags: [a, b\n---\n", "line 3"},
		{"unterminated double quote", "---\ntitle: \"oops\n---\n", "line 2"},
		{"unterminated single quote", "---\ntitle: 'oops\n---\n", "line 2"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ParseFrontmatter(tc.input)
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantLine) {
				t.Fatalf("error %q missing %q", err.Error(), tc.wantLine)
			}
		})
	}
}

func TestParseFrontmatterNoDelimiter(t *testing.T) {
	raw := "# Just markdown\nNo frontmatter here."
	fields, body, err := ParseFrontmatter(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fields) != 0 {
		t.Fatalf("expected empty fields, got %v", fields)
	}
	if body != raw {
		t.Fatalf("body = %q, want %q", body, raw)
	}
}

type blogPost struct {
	Title string
	Order int
	Draft bool
	Tags  []string
}

func decodePost(fm map[string]any) (blogPost, error) {
	title, _ := fm["title"].(string)
	order, _ := fm["order"].(int)
	draft, _ := fm["draft"].(bool)
	tags, _ := fm["tags"].([]string)
	return blogPost{
		Title: title,
		Order: order,
		Draft: draft,
		Tags:  tags,
	}, nil
}

func TestLoadMarkdownCollectionAndQueries(t *testing.T) {
	fsys := fstest.MapFS{
		"posts/zeta.md": &fstest.MapFile{
			Data:    []byte("---\ntitle: Zeta\norder: 1\ndraft: false\ntags: [go]\n---\nZeta body"),
			ModTime: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		},
		"posts/alpha.md": &fstest.MapFile{
			Data:    []byte("---\ntitle: Alpha\norder: 3\ndraft: true\ntags: [wasm]\n---\nAlpha body"),
			ModTime: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		},
		"posts/nested/beta.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Beta\norder: 2\ndraft: false\ntags: [go, ssr]\n---\nBeta body"),
		},
	}

	col, err := LoadCollection(fsys, "posts", MarkdownLoader(decodePost), func(e Entry[blogPost]) error {
		if e.Data.Title == "" {
			return errors.New("title is required")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("LoadCollection: %v", err)
	}
	if col.Len() != 3 {
		t.Fatalf("Len = %d, want 3", col.Len())
	}

	// All() is deterministically sorted by Slug.
	all := col.All()
	gotSlugs := []string{all[0].Slug, all[1].Slug, all[2].Slug}
	wantSlugs := []string{"alpha", "nested/beta", "zeta"}
	if !slices.Equal(gotSlugs, wantSlugs) {
		t.Fatalf("All slugs = %v, want %v", gotSlugs, wantSlugs)
	}

	// Get()
	beta, ok := col.Get("nested/beta")
	if !ok || beta.Data.Title != "Beta" || beta.Body != "Beta body" {
		t.Fatalf("Get(nested/beta) = (%+v, %v)", beta, ok)
	}
	if _, ok := col.Get("missing"); ok {
		t.Fatalf("expected missing slug to return ok=false")
	}

	// Filter()
	published := col.Filter(func(e Entry[blogPost]) bool { return !e.Data.Draft })
	if len(published) != 2 || published[0].Slug != "nested/beta" || published[1].Slug != "zeta" {
		t.Fatalf("Filter published = %+v", published)
	}

	// Sorted()
	byOrder := col.Sorted(func(a, b Entry[blogPost]) bool { return a.Data.Order < b.Data.Order })
	gotOrders := []int{byOrder[0].Data.Order, byOrder[1].Data.Order, byOrder[2].Data.Order}
	if !slices.Equal(gotOrders, []int{1, 2, 3}) {
		t.Fatalf("Sorted orders = %v, want [1 2 3]", gotOrders)
	}
}

func TestLoadCollectionAggregatesAllValidationErrors(t *testing.T) {
	fsys := fstest.MapFS{
		"posts/good.md":       {Data: []byte("---\ntitle: Good\n---\nOK")},
		"posts/bad_syntax.md": {Data: []byte("---\nno colon here\n---\n")},
		"posts/no_title.md":   {Data: []byte("---\norder: 1\n---\nMissing title")},
	}

	_, err := LoadCollection(fsys, "posts", MarkdownLoader(decodePost), func(e Entry[blogPost]) error {
		if e.Data.Title == "" {
			return errors.New("title is required")
		}
		return nil
	})
	if err == nil {
		t.Fatalf("expected aggregate error")
	}
	msg := err.Error()
	for _, want := range []string{"posts/bad_syntax.md", "line 2", "posts/no_title.md", "title is required"} {
		if !strings.Contains(msg, want) {
			t.Errorf("aggregate error %q missing %q", msg, want)
		}
	}
}

func TestLoadJSONCollection(t *testing.T) {
	type author struct {
		Name string `json:"name"`
	}
	fsys := fstest.MapFS{
		"authors/b.json": {Data: []byte(`{"name":"Bob"}`)},
		"authors/a.json": {Data: []byte(`{"name":"Alice"}`)},
	}

	col, err := LoadCollection(fsys, "authors", JSONLoader[author](), nil)
	if err != nil {
		t.Fatalf("LoadCollection JSON: %v", err)
	}
	all := col.All()
	if len(all) != 2 || all[0].Slug != "a" || all[0].Data.Name != "Alice" || all[1].Slug != "b" {
		t.Fatalf("unexpected JSON entries: %+v", all)
	}
}

func TestLiveCollectionReactivityAndMutations(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	lc := NewLiveCollection(ctx, []Entry[string]{
		{Slug: "b", Data: "two"},
		{Slug: "a", Data: "one"},
	})

	var (
		runs    int
		lastLen int
		firstB  string
	)
	rx.WatchSync(ctx, func(tr *rx.Track) {
		runs++
		list := lc.Entries(tr)
		lastLen = len(list)
		if e, ok := lc.Get(tr, "b"); ok {
			firstB = e.Data
		} else {
			firstB = ""
		}
	})

	if runs != 1 || lastLen != 2 || firstB != "two" {
		t.Fatalf("initial watch: runs=%d len=%d b=%q", runs, lastLen, firstB)
	}

	lc.Upsert(Entry[string]{Slug: "c", Data: "three"})
	if lastLen != 3 {
		t.Fatalf("after insert len=%d, want 3", lastLen)
	}

	lc.Upsert(Entry[string]{Slug: "b", Data: "TWO"})
	if firstB != "TWO" {
		t.Fatalf("after update b=%q, want TWO", firstB)
	}

	lc.Delete("b")
	if lastLen != 2 || firstB != "" {
		t.Fatalf("after delete len=%d b=%q, want 2 \"\"", lastLen, firstB)
	}

	lc.Replace([]Entry[string]{{Slug: "z", Data: "last"}})
	if lastLen != 1 {
		t.Fatalf("after replace len=%d, want 1", lastLen)
	}
}

func TestLiveCollectionPollingStopsOnOwnerDispose(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	lc := NewLiveCollection[string](ctx, nil)

	var calls atomic.Int32
	polled := make(chan struct{}, 1)
	stop := lc.StartPolling(ctx, 10*time.Millisecond, func(_ context.Context) ([]Entry[string], error) {
		n := calls.Add(1)
		if n == 1 {
			select {
			case polled <- struct{}{}:
			default:
			}
		}
		return []Entry[string]{{Slug: "tick", Data: "ok"}}, nil
	})

	select {
	case <-polled:
	case <-time.After(2 * time.Second):
		stop()
		t.Fatalf("timed out waiting for poll tick")
	}

	// Wait briefly for Replace to finish.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, ok := lc.Get(rx.Untracked(), "tick"); ok {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if e, ok := lc.Get(rx.Untracked(), "tick"); !ok || e.Data != "ok" {
		stop()
		t.Fatalf("expected polled entry 'tick', got (%+v, %v)", e, ok)
	}

	// Disposing the owner must cancel polling cleanly.
	owner.Dispose()
	countAfterDispose := calls.Load()
	time.Sleep(50 * time.Millisecond)
	if got := calls.Load(); got != countAfterDispose {
		t.Fatalf("polling continued after owner dispose: %d -> %d", countAfterDispose, got)
	}
	// stop() must remain idempotent.
	stop()
}
