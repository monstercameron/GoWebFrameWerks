package tools

import (
	"fmt"
	"go/ast"
)

// This file holds the third-pass rules of the v1.6.0 codemod: the Get prefix
// removal, functions that now return an rx.Getter, and the web, auth and
// column handles that became tracked reads. They share the v16Walker and the
// FW-UPDATE-V16-NAMES rule code with update_v16.go.

const (
	fwAuthPkgPath     = fwModulePath + "/auth"
	fwColumnPkgPath   = fwModulePath + "/column"
	fwDevicePkgPath   = fwModulePath + "/web/device"
	fwMediaPkgPath    = fwModulePath + "/web/media"
	fwPushPkgPath     = fwModulePath + "/web/push"
	fwStoragePkgPath  = fwModulePath + "/web/storage"
	fwIDBPkgPath      = fwModulePath + "/web/storage/idb"
	fwIDBSyncPkgPath  = fwModulePath + "/web/storage/idb/sync"
	fwPWAPkgPath      = fwModulePath + "/web/pwa"
	fwRealtimePkgPath = fwModulePath + "/web/realtime"
)

// updateV16Pass3Renames are package functions that lost their Get prefix.
var updateV16Pass3Renames = map[string]map[string]string{
	fwAuthPkgPath:    {"GetPasskey": "RequestPasskey"},
	fwDevicePkgPath:  {"GetCurrentPosition": "CurrentPosition", "GetNetworkInfo": "Network"},
	fwMediaPkgPath:   {"GetUserMedia": "UserMedia"},
	fwPushPkgPath:    {"GetSubscription": "Subscription"},
	fwStoragePkgPath: {"GetCookie": "Cookie"},
	fwIDBPkgPath: {
		"GetAll": "All", "GetAllKeys": "AllKeys", "GetRange": "Range",
		"TxGetRange": "TxRange", "TxGetByIndex": "TxByIndex",
	},
}

// updateV16GetterFuncs are package functions whose result changed from a
// handle (rx.Read or *rx.Signal) to an rx.Getter.
var updateV16GetterFuncs = map[string][]string{
	fwRxPkgPath:     {"Const", "Deferred", "DeferredEqual", "TransitionPending"},
	fwAnimPkgPath:   {"MotionPreference"},
	fwHPkgPath:      {"ActivityVisible"},
	fwI18nPkgPath:   {"Locale"},
	fwAppPkgPath:    {"WatchMemoryPressure"},
	fwDevicePkgPath: {"ObserveMotion", "ObserveOrientation"},
	fwPWAPkgPath:    {"Online"},
	fwObserversPkgPath: {
		"MediaQuery", "MatchMedia", "PrefersDark", "PrefersHighContrast", "ReducedMotion",
		"PageVisibility", "WindowFocused", "ViewportSize", "ElementSize", "ObserveResize",
		"ObserveIntersection",
	},
}

func init() {
	for pkg, names := range updateV16Pass3Renames {
		updateV16Renames[pkg] = names
	}
	for name, spec := range map[string]struct {
		to    string
		argcs []int
		pkgs  []string
	}{
		"Paused":    {"IsPaused", []int{1}, []string{fwPWAPkgPath}},
		"GetString": {"Get", []int{1}, []string{fwColumnPkgPath}},
		"SetString": {"Set", []int{2}, []string{fwColumnPkgPath}},
		"GetID":     {"ID", []int{1}, []string{fwColumnPkgPath}},
	} {
		updateV16Methods[name] = spec
	}
	updateV16HandleReads = append(updateV16HandleReads,
		v16HandleRead{name: "UpdateAvailable", to: "IsUpdateAvailable", pkgs: []string{fwPWAPkgPath}, untracked: true},
		v16HandleRead{name: "CanInstall", to: "CanInstall", pkgs: []string{fwPWAPkgPath}, untracked: true},
		v16HandleRead{name: "AtLeast", to: "IsAtLeast", argc: 1, pkgs: []string{fwObserversPkgPath}, untracked: true},
		v16HandleRead{name: "Below", to: "IsBelow", argc: 1, pkgs: []string{fwObserversPkgPath}, untracked: true},
		v16HandleRead{name: "Loading", to: "IsLoading", pkgs: []string{fwIDBPkgPath, fwRPCPkgPath, fwI18nPkgPath}, untracked: true, quiet: true},
		v16HandleRead{name: "VersionOutdated", to: "IsVersionOutdated", pkgs: []string{fwIDBPkgPath}, untracked: true},
		v16HandleRead{name: "Ready", to: "IsReady", pkgs: []string{fwIDBSyncPkgPath}, untracked: true, quiet: true},
		v16HandleRead{name: "Authenticated", to: "IsAuthenticated", pkgs: []string{fwAuthPkgPath}, untracked: true},
		v16HandleRead{name: "Err", to: "Err", pkgs: []string{fwIDBPkgPath, fwIDBSyncPkgPath, fwRealtimePkgPath}, untracked: true, quiet: true},
		v16HandleRead{name: "Status", to: "Status", pkgs: []string{fwIDBSyncPkgPath}, untracked: true, quiet: true},
		v16HandleRead{name: "PendingCount", to: "PendingCount", pkgs: []string{fwIDBSyncPkgPath}, untracked: true},
		v16HandleRead{name: "IsLeader", to: "IsLeader", pkgs: []string{fwIDBSyncPkgPath, fwRealtimePkgPath}, untracked: true},
		v16HandleRead{name: "LeaderID", to: "LeaderID", pkgs: []string{fwRealtimePkgPath}, untracked: true},
		v16HandleRead{name: "Peers", to: "Peers", pkgs: []string{fwRealtimePkgPath}, untracked: true},
		v16HandleRead{name: "Presence", to: "Presence", pkgs: []string{fwIDBSyncPkgPath, fwRealtimePkgPath}, untracked: true},
	)
	updateV16Reorders = append(updateV16Reorders, v16Reorder{
		pkg: fwIDBPkgPath, name: "NewVersionedCodec", argc: 4, perm: []int{0, 2, 1, 3},
		isOld: func(k []argKind) bool { return k[1] == kindFn && k[2] != kindFn },
		isNew: func(k []argKind) bool { return k[2] == kindFn && k[1] != kindFn },
	})
	updateV16Advisories = append(updateV16Advisories,
		v16Advisory{name: "Get", shape: v16ShapeNoneNoArgs, to: "Peek", pkgs: []string{fwAuthPkgPath}, note: "auth.Session.Get() was the untracked read and is now Peek(); Get(t) is the tracked read, so check which one this receiver is"},
		v16Advisory{name: "Track", shape: v16ShapeAnyOne, to: "Get", pkgs: []string{fwAuthPkgPath}, note: "auth.Session.Track(t) is now Get(t), and the old untracked Get() is now Peek()"},
	)
}

func (w *v16Walker) getterFunc(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	for pkg, names := range updateV16GetterFuncs {
		name, ok := w.pkgs[pkg].member(unwrapGenericFun(call.Fun))
		if !ok {
			continue
		}
		for _, n := range names {
			if n == name {
				return true
			}
		}
	}
	return false
}

// untracked builds rx.Untracked() for the file's rx import.
func (w *v16Walker) untracked() (ast.Expr, bool) {
	fn, ok := w.rxMember("Untracked")
	if !ok {
		return nil, false
	}
	return &ast.CallExpr{Fun: fn}, true
}

// getterResultCall rewrites f(args).Get(t) to f(args)(t) and f(args).Peek() to
// f(args)(rx.Untracked()) for the functions that now return an rx.Getter.
func (w *v16Walker) getterResultCall(x *ast.CallExpr) bool {
	sel, ok := x.Fun.(*ast.SelectorExpr)
	if !ok || x.Ellipsis.IsValid() || !w.getterFunc(sel.X) {
		return false
	}
	pos := x.Pos()
	before := formatASTExpr(w.fset, x)
	switch {
	case sel.Sel.Name == "Get" && len(x.Args) == 1:
		x.Fun = sel.X
	case sel.Sel.Name == "Peek" && len(x.Args) == 0:
		u, ok := w.untracked()
		if !ok {
			w.addHint(pos, ".Peek", "g(rx.Untracked())", fmt.Sprintf("%s: the function now returns an rx.Getter; write %s(rx.Untracked()) (add an import of %q).", before, formatASTExpr(w.fset, sel.X), fwRxPkgPath))
			return true
		}
		x.Fun = sel.X
		x.Args = []ast.Expr{u}
	default:
		return false
	}
	w.addEdit(pos, before, formatASTExpr(w.fset, x))
	return true
}

// getterValues turns f(args).Get method values into f(args) before the main walk.
func (w *v16Walker) getterValues() {
	replaceExprs(w.file, func(e ast.Expr) ast.Expr {
		s, ok := e.(*ast.SelectorExpr)
		if !ok || s.Sel.Name != "Get" || !w.getterFunc(s.X) {
			return e
		}
		w.addEdit(s.Pos(), formatASTExpr(w.fset, s), formatASTExpr(w.fset, s.X))
		return s.X
	})
}

// peekGetter rewrites getter.Peek() to getter(rx.Untracked()) for followed variables.
func (w *v16Walker) peekGetter(x *ast.CallExpr, sel *ast.SelectorExpr) bool {
	if sel.Sel.Name != "Peek" || len(x.Args) != 0 {
		return false
	}
	id, ok := w.getterIdent(sel.X)
	if !ok {
		return false
	}
	u, ok := w.untracked()
	if !ok {
		return false
	}
	before := formatASTExpr(w.fset, x)
	x.Fun = id
	x.Args = []ast.Expr{u}
	w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
	return true
}

// implementation reports hand-written implementations of interfaces whose
// method changed, which a syntactic tool cannot rewrite safely.
func (w *v16Walker) implementation(d *ast.FuncDecl) {
	if d.Recv == nil {
		return
	}
	switch {
	case d.Name.Name == "GetUserMedia" && w.imports[fwMediaPkgPath]:
		w.addHint(d.Pos(), "GetUserMedia", "UserMedia", "media.Provider.GetUserMedia is now UserMedia; rename this method so the type still implements the interface.")
	case d.Name.Name == "IsLeader" && d.Type.Params.NumFields() == 0 && w.imports[fwIDBSyncPkgPath]:
		w.addHint(d.Pos(), "IsLeader", "IsLeader(t *rx.Track) bool", "idbsync.LeaderElection.IsLeader() *rx.Signal[bool] is now IsLeader(t *rx.Track) bool; change this implementation to match.")
	}
}

// localeAssert reports the type assertion that reached the writable locale.
func (w *v16Walker) localeAssert(x *ast.TypeAssertExpr) {
	call, ok := x.X.(*ast.CallExpr)
	if !ok {
		return
	}
	if name, ok := w.pkgs[fwI18nPkgPath].member(call.Fun); ok && name == "Locale" {
		w.addHint(x.Pos(), "i18n.Locale", "i18n.WithLocaleSignal(ctx, sig)", "i18n.Locale(ctx) returns an rx.Getter now, so the assertion to the writable signal fails; keep the signal you bind with i18n.WithLocaleSignal(ctx, sig) instead.")
	}
}
