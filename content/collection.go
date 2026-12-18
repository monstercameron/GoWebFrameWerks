package content

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
)

// Entry represents a single validated content item loaded from an fs.FS.
type Entry[T any] struct {
	Slug    string
	Path    string
	Data    T
	Body    string
	ModTime time.Time
}

// Loader decodes raw file bytes into typed frontmatter/metadata Data and an
// optional content Body string.
type Loader[T any] func(path string, raw []byte) (T, string, error)

// MarkdownLoader returns a Loader that parses YAML-subset frontmatter via
// ParseFrontmatter and decodes the parsed fields with decode.
func MarkdownLoader[T any](decode func(frontmatter map[string]any) (T, error)) Loader[T] {
	return func(_ string, raw []byte) (T, string, error) {
		var zero T
		if decode == nil {
			return zero, "", errors.New("content: nil markdown decoder")
		}
		fields, body, err := ParseFrontmatter(string(raw))
		if err != nil {
			return zero, "", err
		}
		data, err := decode(fields)
		if err != nil {
			return zero, "", err
		}
		return data, body, nil
	}
}

// JSONLoader returns a Loader that decodes raw JSON bytes into T.
func JSONLoader[T any]() Loader[T] {
	return func(_ string, raw []byte) (T, string, error) {
		var data T
		if err := json.Unmarshal(raw, &data); err != nil {
			return data, "", err
		}
		return data, "", nil
	}
}

// Collection holds an immutable, deterministically slug-sorted set of content entries.
type Collection[T any] struct {
	entries []Entry[T]
	bySlug  map[string]int
}

type aggregateError struct {
	msg  string
	errs []error
}

func (e *aggregateError) Error() string   { return e.msg }
func (e *aggregateError) Unwrap() []error { return e.errs }

// LoadCollection walks dir inside fsys, decodes every file with loader, and
// validates every entry with validate (when non-nil). Every failing file is
// collected before returning a single aggregate error listing each path and reason.
func LoadCollection[T any](
	fsys fs.FS,
	dir string,
	loader Loader[T],
	validate func(Entry[T]) error,
) (*Collection[T], error) {
	if fsys == nil {
		return nil, errors.New("content: nil filesystem")
	}
	if loader == nil {
		return nil, errors.New("content: nil loader")
	}

	root := "."
	if strings.TrimSpace(dir) != "" {
		root = path.Clean(strings.TrimSpace(dir))
	}

	var (
		entries  []Entry[T]
		seenSlug = make(map[string]string)
		errLines []string
		rawErrs  []error
	)

	recordErr := func(filePath string, err error) {
		errLines = append(errLines, "  - "+filePath+": "+err.Error())
		rawErrs = append(rawErrs, err)
	}

	walkErr := fs.WalkDir(fsys, root, func(filePath string, d fs.DirEntry, err error) error {
		if err != nil {
			recordErr(filePath, err)
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}

		raw, err := fs.ReadFile(fsys, filePath)
		if err != nil {
			recordErr(filePath, err)
			return nil
		}

		var modTime time.Time
		if info, err := d.Info(); err == nil && info != nil {
			modTime = info.ModTime()
		}

		data, body, err := loader(filePath, raw)
		if err != nil {
			recordErr(filePath, err)
			return nil
		}

		slug := deriveSlug(root, filePath)
		if prevPath, dup := seenSlug[slug]; dup {
			recordErr(filePath, errors.New("duplicate slug "+slug+" (already loaded from "+prevPath+")"))
			return nil
		}
		seenSlug[slug] = filePath

		entry := Entry[T]{
			Slug:    slug,
			Path:    filePath,
			Data:    data,
			Body:    body,
			ModTime: modTime,
		}
		if validate != nil {
			if err := validate(entry); err != nil {
				recordErr(filePath, err)
				return nil
			}
		}
		entries = append(entries, entry)
		return nil
	})
	if walkErr != nil {
		recordErr(root, walkErr)
	}

	if len(errLines) > 0 {
		return nil, &aggregateError{
			msg:  "content: collection validation failed:\n" + strings.Join(errLines, "\n"),
			errs: rawErrs,
		}
	}

	slices.SortFunc(entries, compareEntriesBySlug[T])
	bySlug := make(map[string]int, len(entries))
	for i := range entries {
		bySlug[entries[i].Slug] = i
	}
	return &Collection[T]{
		entries: entries,
		bySlug:  bySlug,
	}, nil
}

func deriveSlug(root, filePath string) string {
	rel := filePath
	if root != "." {
		rel = strings.TrimPrefix(filePath, root+"/")
	}
	ext := path.Ext(rel)
	if ext != "" {
		rel = strings.TrimSuffix(rel, ext)
	}
	return rel
}

func compareEntriesBySlug[T any](a, b Entry[T]) int {
	return strings.Compare(a.Slug, b.Slug)
}

// All returns a defensive copy of all entries sorted deterministically by Slug.
func (c *Collection[T]) All() []Entry[T] {
	if c == nil || len(c.entries) == 0 {
		return nil
	}
	return slices.Clone(c.entries)
}

// Get returns the entry matching slug, if present.
func (c *Collection[T]) Get(slug string) (Entry[T], bool) {
	if c == nil {
		var zero Entry[T]
		return zero, false
	}
	idx, ok := c.bySlug[slug]
	if !ok {
		var zero Entry[T]
		return zero, false
	}
	return c.entries[idx], true
}

// Filter returns a slice of entries matching pred, preserving Slug order.
func (c *Collection[T]) Filter(pred func(Entry[T]) bool) []Entry[T] {
	if c == nil || pred == nil || len(c.entries) == 0 {
		return nil
	}
	var out []Entry[T]
	for i := range c.entries {
		if pred(c.entries[i]) {
			out = append(out, c.entries[i])
		}
	}
	return out
}

// Sorted returns a new slice sorted stably according to less.
func (c *Collection[T]) Sorted(less func(a, b Entry[T]) bool) []Entry[T] {
	if c == nil || len(c.entries) == 0 {
		return nil
	}
	out := slices.Clone(c.entries)
	if less != nil {
		slices.SortStableFunc(out, func(a, b Entry[T]) int {
			switch {
			case less(a, b):
				return -1
			case less(b, a):
				return 1
			default:
				return 0
			}
		})
	}
	return out
}

// Len returns the number of entries in the collection.
func (c *Collection[T]) Len() int {
	if c == nil {
		return 0
	}
	return len(c.entries)
}
