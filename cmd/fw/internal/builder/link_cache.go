package builder

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultLinkCacheMaxBytes is the default 256 MiB LRU limit for the Wasm link cache.
	DefaultLinkCacheMaxBytes int64 = 256 << 20
	linkCacheMainFile              = "app.wasm"
)

var (
	linkCacheSidecarExts = []string{".gz", ".br", ".sym"}
	reLinkCacheKey       = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
)

// LinkCache manages a content-addressed, LRU-evicted persistent cache of linked
// Wasm artifacts and their optional .gz/.br/.sym sidecars.
type LinkCache struct {
	Dir      string
	MaxBytes int64
}

// LinkCacheStats summarizes the current contents of a LinkCache directory.
type LinkCacheStats struct {
	Entries    int   `json:"entries"`
	TotalBytes int64 `json:"totalBytes"`
}

// NewLinkCache creates a LinkCache rooted at dir with the given byte budget.
// When dir is empty it defaults to `.fw/link-cache`; when maxBytes <= 0 it
// defaults to DefaultLinkCacheMaxBytes (256 MiB).
func NewLinkCache(dir string, maxBytes int64) *LinkCache {
	if strings.TrimSpace(dir) == "" {
		dir = filepath.Join(".fw", "link-cache")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultLinkCacheMaxBytes
	}
	return &LinkCache{
		Dir:      dir,
		MaxBytes: maxBytes,
	}
}

func isValidLinkCacheKey(key string) bool {
	if key == "" || strings.Contains(key, "..") {
		return false
	}
	return reLinkCacheKey.MatchString(key)
}

// ComputeLinkCacheKey deterministically hashes Go version, build tags, profile,
// go.mod/go.sum (if present), and all non-test .go source files under projectDir
// into a SHA-256 hex digest.
func ComputeLinkCacheKey(projectDir string, buildTags []string, profile string, goVersion string) (string, error) {
	if strings.TrimSpace(projectDir) == "" {
		return "", fmt.Errorf("link cache key: projectDir must not be empty")
	}
	if strings.TrimSpace(goVersion) == "" {
		goVersion = runtime.Version()
	}

	tags := make([]string, 0, len(buildTags))
	seenTag := make(map[string]bool, len(buildTags))
	for _, t := range buildTags {
		t = strings.TrimSpace(t)
		if t == "" || seenTag[t] {
			continue
		}
		seenTag[t] = true
		tags = append(tags, t)
	}
	sort.Strings(tags)

	h := sha256.New()
	writeField := func(label, val string) {
		_, _ = h.Write([]byte(label))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(strconv.Itoa(len(val))))
		_, _ = h.Write([]byte{':'})
		_, _ = h.Write([]byte(val))
		_, _ = h.Write([]byte{'\n'})
	}

	writeField("schema", "fw-link-cache-v1")
	writeField("goVersion", goVersion)
	writeField("profile", profile)
	writeField("tags", strings.Join(tags, ","))

	for _, modFile := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join(projectDir, modFile))
		if err != nil {
			if os.IsNotExist(err) {
				writeField(modFile, "absent")
				continue
			}
			return "", fmt.Errorf("link cache key: read %s: %w", modFile, err)
		}
		writeField(modFile, "present")
		_, _ = h.Write([]byte(strconv.Itoa(len(data))))
		_, _ = h.Write([]byte{':'})
		_, _ = h.Write(data)
		_, _ = h.Write([]byte{'\n'})
	}

	type sourceEntry struct {
		rel  string
		data []byte
	}
	var sources []sourceEntry
	err := walkGoFiles(projectDir, func(filePath string, src []byte) error {
		rel, err := filepath.Rel(projectDir, filePath)
		if err != nil {
			return err
		}
		sources = append(sources, sourceEntry{
			rel:  filepath.ToSlash(rel),
			data: src,
		})
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("link cache key: walk %s: %w", projectDir, err)
	}
	sort.Slice(sources, func(i, j int) bool {
		return sources[i].rel < sources[j].rel
	})
	for _, s := range sources {
		writeField("file", s.rel)
		_, _ = h.Write([]byte(strconv.Itoa(len(s.data))))
		_, _ = h.Write([]byte{':'})
		_, _ = h.Write(s.data)
		_, _ = h.Write([]byte{'\n'})
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// Get restores the cached Wasm artifact (and any .gz/.br/.sym sidecars) for key
// into dstWasm and updates the entry's mtime for LRU recency.
func (c *LinkCache) Get(key string, dstWasm string) (bool, error) {
	if !isValidLinkCacheKey(key) {
		return false, fmt.Errorf("link cache get: invalid key %q", key)
	}
	if strings.TrimSpace(dstWasm) == "" {
		return false, fmt.Errorf("link cache get: dstWasm must not be empty")
	}

	entryDir := filepath.Join(c.Dir, key)
	cachedMain := filepath.Join(entryDir, linkCacheMainFile)
	info, err := os.Stat(cachedMain)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("link cache get: stat %s: %w", cachedMain, err)
	}
	if info.IsDir() {
		return false, nil
	}

	if err := os.MkdirAll(filepath.Dir(dstWasm), 0o755); err != nil {
		return false, fmt.Errorf("link cache get: mkdir %s: %w", filepath.Dir(dstWasm), err)
	}
	if err := copyFileAtomic(cachedMain, dstWasm); err != nil {
		return false, fmt.Errorf("link cache get: restore %s: %w", dstWasm, err)
	}

	now := time.Now()
	_ = os.Chtimes(cachedMain, now, now)
	for _, ext := range linkCacheSidecarExts {
		srcSidecar := cachedMain + ext
		if st, err := os.Stat(srcSidecar); err == nil && !st.IsDir() {
			if err := copyFileAtomic(srcSidecar, dstWasm+ext); err != nil {
				return false, fmt.Errorf("link cache get: restore sidecar %s: %w", dstWasm+ext, err)
			}
			_ = os.Chtimes(srcSidecar, now, now)
		}
	}
	_ = os.Chtimes(entryDir, now, now)
	return true, nil
}

// Put atomically stores srcWasm (plus any existing .gz/.br/.sym sidecars) under
// `<Dir>/<key>/` and evicts oldest LRU entries when total cache size exceeds
// MaxBytes.
func (c *LinkCache) Put(key string, srcWasm string) error {
	if !isValidLinkCacheKey(key) {
		return fmt.Errorf("link cache put: invalid key %q", key)
	}
	info, err := os.Stat(srcWasm)
	if err != nil {
		return fmt.Errorf("link cache put: stat %s: %w", srcWasm, err)
	}
	if info.IsDir() {
		return fmt.Errorf("link cache put: %s is a directory", srcWasm)
	}

	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		return fmt.Errorf("link cache put: mkdir %s: %w", c.Dir, err)
	}

	stageDir, err := os.MkdirTemp(c.Dir, ".tmp-"+key+"-*")
	if err != nil {
		return fmt.Errorf("link cache put: create staging dir: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()

	now := time.Now()
	stagedMain := filepath.Join(stageDir, linkCacheMainFile)
	if err := copyFile(srcWasm, stagedMain); err != nil {
		return fmt.Errorf("link cache put: copy wasm: %w", err)
	}
	_ = os.Chtimes(stagedMain, now, now)

	for _, ext := range linkCacheSidecarExts {
		srcSidecar := srcWasm + ext
		if st, err := os.Stat(srcSidecar); err == nil && !st.IsDir() {
			dstSidecar := stagedMain + ext
			if err := copyFile(srcSidecar, dstSidecar); err != nil {
				return fmt.Errorf("link cache put: copy sidecar %s: %w", ext, err)
			}
			_ = os.Chtimes(dstSidecar, now, now)
		}
	}
	_ = os.Chtimes(stageDir, now, now)

	targetDir := filepath.Join(c.Dir, key)
	var backupDir string
	if _, err := os.Stat(targetDir); err == nil {
		backupDir = filepath.Join(c.Dir, fmt.Sprintf(".tmp-old-%s-%d", key, now.UnixNano()))
		if err := os.Rename(targetDir, backupDir); err != nil {
			if rmErr := os.RemoveAll(targetDir); rmErr != nil {
				return fmt.Errorf("link cache put: replace existing entry %s: %w", key, rmErr)
			}
			backupDir = ""
		}
	}

	if err := os.Rename(stageDir, targetDir); err != nil {
		if backupDir != "" {
			_ = os.Rename(backupDir, targetDir)
		}
		return fmt.Errorf("link cache put: commit entry %s: %w", key, err)
	}
	cleanup = false
	if backupDir != "" {
		_ = os.RemoveAll(backupDir)
	}

	if c.MaxBytes > 0 {
		if err := c.evict(key); err != nil {
			return err
		}
	}
	return nil
}

// Stats returns the number of cached entries and their combined byte size.
func (c *LinkCache) Stats() LinkCacheStats {
	entries, total := c.listEntries()
	return LinkCacheStats{
		Entries:    len(entries),
		TotalBytes: total,
	}
}

type cacheEntryInfo struct {
	key     string
	dir     string
	bytes   int64
	modTime time.Time
}

func (c *LinkCache) listEntries() ([]cacheEntryInfo, int64) {
	dirEntries, err := os.ReadDir(c.Dir)
	if err != nil {
		return nil, 0
	}
	var out []cacheEntryInfo
	var total int64
	for _, de := range dirEntries {
		if !de.IsDir() || strings.HasPrefix(de.Name(), ".tmp-") {
			continue
		}
		entryDir := filepath.Join(c.Dir, de.Name())
		mainInfo, err := os.Stat(filepath.Join(entryDir, linkCacheMainFile))
		if err != nil || mainInfo.IsDir() {
			continue
		}
		dirInfo, err := de.Info()
		var latest time.Time
		if err == nil {
			latest = dirInfo.ModTime()
		}
		var size int64
		files, err := os.ReadDir(entryDir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() {
				continue
			}
			fi, err := f.Info()
			if err != nil {
				continue
			}
			size += fi.Size()
			if fi.ModTime().After(latest) {
				latest = fi.ModTime()
			}
		}
		total += size
		out = append(out, cacheEntryInfo{
			key:     de.Name(),
			dir:     entryDir,
			bytes:   size,
			modTime: latest,
		})
	}
	return out, total
}

func (c *LinkCache) evict(keepKey string) error {
	entries, total := c.listEntries()
	if total <= c.MaxBytes {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].modTime.Equal(entries[j].modTime) {
			return entries[i].modTime.Before(entries[j].modTime)
		}
		return entries[i].key < entries[j].key
	})
	for _, e := range entries {
		if total <= c.MaxBytes {
			break
		}
		if e.key == keepKey {
			continue
		}
		if err := os.RemoveAll(e.dir); err != nil {
			return fmt.Errorf("link cache evict: remove %s: %w", e.key, err)
		}
		total -= e.bytes
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func copyFileAtomic(src, dst string) error {
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".fw-cache-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	in, err := os.Open(src)
	if err != nil {
		_ = tmp.Close()
		return err
	}
	_, copyErr := io.Copy(tmp, in)
	closeInErr := in.Close()
	closeTmpErr := tmp.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeInErr != nil {
		return closeInErr
	}
	if closeTmpErr != nil {
		return closeTmpErr
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}
