//go:build fwdev

package devhook

import (
	"runtime"
	"slices"
	"strings"
	"sync"
	"unsafe"
)

// maxTrackedComponents bounds the component registry so a page that mounts a
// very large list cannot grow it without limit; later components go untracked.
const maxTrackedComponents = 65536

type componentEntry struct {
	info    ComponentInfo
	reads   func() []ComponentRead
	effects func() []ComponentEffect
}

var (
	componentMu  sync.Mutex
	componentMap = make(map[uint64]*componentEntry)
	componentSeq uint64
)

// RecordComponent registers ownerID as a component with the identity in meta.
// parentComponentID is the owner ID of the nearest ancestor component (0 for
// none). Recording an owner again replaces its identity but keeps its order.
func RecordComponent(ownerID, parentComponentID uint64, meta ComponentMeta) {
	if ownerID == 0 {
		return
	}
	componentMu.Lock()
	defer componentMu.Unlock()
	e, ok := componentMap[ownerID]
	if !ok {
		if len(componentMap) >= maxTrackedComponents {
			return
		}
		componentSeq++
		e = &componentEntry{info: ComponentInfo{OwnerID: ownerID, Seq: componentSeq}}
		componentMap[ownerID] = e
	}
	e.info.ParentID = parentComponentID
	e.info.Name = meta.Name
	e.info.Kind = meta.Kind
	e.info.File = meta.File
	e.info.Line = meta.Line
	e.info.Key = meta.Key
	e.info.HasKey = meta.HasKey
	if meta.Route != "" {
		e.info.Route = meta.Route
	}
	e.reads = meta.Reads
	e.effects = meta.Effects
}

// RenameComponent gives the component registered for ownerID an explicit name
// and, when file is not empty, a source location. It reports whether ownerID is
// a registered component.
func RenameComponent(ownerID uint64, name, file string, line int) bool {
	componentMu.Lock()
	defer componentMu.Unlock()
	e, ok := componentMap[ownerID]
	if !ok {
		return false
	}
	e.info.Name = name
	if file != "" {
		e.info.File = file
		e.info.Line = line
	}
	return true
}

// HasComponent reports whether ownerID is a registered component.
func HasComponent(ownerID uint64) bool {
	componentMu.Lock()
	_, ok := componentMap[ownerID]
	componentMu.Unlock()
	return ok
}

// forgetComponent drops the registry entry of a disposed owner.
func forgetComponent(ownerID uint64) {
	componentMu.Lock()
	delete(componentMap, ownerID)
	componentMu.Unlock()
}

// ResetComponents clears the component registry.
func ResetComponents() {
	componentMu.Lock()
	clear(componentMap)
	componentSeq = 0
	componentMu.Unlock()
}

// Components returns every registered component in creation order, with the
// direct component child count filled in.
func Components() []ComponentInfo {
	componentMu.Lock()
	out := make([]ComponentInfo, 0, len(componentMap))
	for _, e := range componentMap {
		out = append(out, e.info)
	}
	componentMu.Unlock()
	if len(out) == 0 {
		return nil
	}
	slices.SortFunc(out, func(a, b ComponentInfo) int {
		switch {
		case a.Seq < b.Seq:
			return -1
		case a.Seq > b.Seq:
			return 1
		}
		return 0
	})
	counts := make(map[uint64]int, len(out))
	for i := range out {
		if out[i].ParentID != 0 {
			counts[out[i].ParentID]++
		}
	}
	for i := range out {
		out[i].ChildCount = counts[out[i].OwnerID]
	}
	return out
}

// ComponentByID returns one registered component with its reactive inputs read
// now. The reads and effects callbacks run outside every devhook lock.
func ComponentByID(ownerID uint64) (ComponentDetail, bool) {
	componentMu.Lock()
	e, ok := componentMap[ownerID]
	var (
		info    ComponentInfo
		reads   func() []ComponentRead
		effects func() []ComponentEffect
	)
	if ok {
		info, reads, effects = e.info, e.reads, e.effects
	}
	children := 0
	if ok {
		for _, o := range componentMap {
			if o.info.ParentID == ownerID {
				children++
			}
		}
	}
	componentMu.Unlock()
	if !ok {
		return ComponentDetail{}, false
	}
	info.ChildCount = children
	d := ComponentDetail{ComponentInfo: info}
	if reads != nil {
		d.Reads = reads()
	}
	if effects != nil {
		d.Effects = effects()
	}
	return d, true
}

// FuncPC returns the code pointer of the function value fn, which is the same
// for every closure made from one function literal, or 0 for a nil one. It reads
// the pointer out of the function value, so it needs no reflect and does not
// allocate. fn must hold a function.
func FuncPC(fn any) uintptr {
	if fn == nil {
		return 0
	}
	closure := (*[2]unsafe.Pointer)(unsafe.Pointer(&fn))[1]
	if closure == nil {
		return 0
	}
	return *(*uintptr)(closure)
}

// FuncLocation returns the symbol-table name, file and line of the function
// value fn; a nil one yields the zero FuncLoc.
func FuncLocation(fn any) FuncLoc {
	pc := FuncPC(fn)
	if pc == 0 {
		return FuncLoc{}
	}
	f := runtime.FuncForPC(pc)
	if f == nil {
		return FuncLoc{}
	}
	file, line := f.FileLine(f.Entry())
	return FuncLoc{Name: shortFuncName(f.Name()), File: recordSource(file, line), Line: line}
}

// CallerLocation returns the "pkg/file.go" and line of the frame skip levels
// above the caller of CallerLocation (0 is the caller itself).
func CallerLocation(skip int) (file string, line int) {
	if skip < 0 {
		skip = 0
	}
	_, f, l, ok := runtime.Caller(1 + skip)
	if !ok || f == "" || l <= 0 {
		return "", 0
	}
	return recordSource(f, l), l
}

// sourcePos is a location as components and signals show it.
type sourcePos struct {
	file string
	line int
}

var (
	sourceMu sync.Mutex
	// sourcePaths maps a shown location to the full path in the binary. It holds one
	// entry per code location, so the code bounds it. An empty path marks two files
	// that share a short name and line.
	sourcePaths = make(map[sourcePos]string)
)

// recordSource remembers the full path of file:line and returns its short form.
func recordSource(file string, line int) string {
	file = strings.ReplaceAll(file, "\\", "/")
	pos := sourcePos{file: shortFile(file), line: line}
	sourceMu.Lock()
	if prev, ok := sourcePaths[pos]; !ok {
		sourcePaths[pos] = file
	} else if prev != file {
		sourcePaths[pos] = ""
	}
	sourceMu.Unlock()
	return pos.file
}

// SourcePath returns the absolute path of a location that FuncLocation or
// CallerLocation returned, with forward slashes, so an editor link can open it. It
// returns "" when the location is unknown or shared by two files, and in a -trimpath
// build, whose binary has no absolute paths.
func SourcePath(file string, line int) string {
	sourceMu.Lock()
	path := sourcePaths[sourcePos{file: file, line: line}]
	sourceMu.Unlock()
	if strings.HasPrefix(path, "/") || (len(path) > 2 && path[1] == ':' && path[2] == '/') {
		return path
	}
	return ""
}

// shortFuncName drops the module path from a symbol name: the
// "github.com/x/y/app.Foo.func1" form becomes "app.Foo.func1".
func shortFuncName(name string) string {
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// shortFile keeps the last two path elements so annotations stay compact and
// carry no machine-specific directory, matching h.SrcLoc.
func shortFile(file string) string {
	file = strings.ReplaceAll(file, "\\", "/")
	last := strings.LastIndexByte(file, '/')
	if last < 0 {
		return file
	}
	prev := strings.LastIndexByte(file[:last], '/')
	if prev < 0 {
		return file
	}
	return file[prev+1:]
}
