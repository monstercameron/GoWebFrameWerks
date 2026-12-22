package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
)

type flagDef struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Default     any    `json:"default"`
	Description string `json:"description,omitempty"`
}

func (s *Server) registerConfigAndBuildTools() {
	// --- Lease tools ---
	s.registerTool(toolDef{
		Name:        "fw_lease_acquire",
		Description: "Acquire an exclusive write lease (ttlSec <= 300) required by mutating MCP tools",
		InputSchema: objSchema(map[string]any{
			"holder": strProp("Caller identifier"),
			"reason": strProp("Short reason for write lease"),
			"ttlSec": intProp("Lease TTL in seconds (max 300)"),
		}, "holder"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			holder, _ := args["holder"].(string)
			reason, _ := args["reason"].(string)
			ttl := intArg(args, "ttlSec", 60)
			lease, err, code := s.leases.Acquire(holder, reason, ttl)
			if err != nil {
				if code == CodeLeaseConflict {
					return mcpToolCallResult{}, &rpcError{Code: CodeLeaseConflict, Message: err.Error()}
				}
				return toolErr("FW-MCP-LEASE", err.Error(), "Use ttlSec between 1 and 300.", false, nil), nil
			}
			return toolOK("", lease), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_lease_renew",
		Description: "Renew an active write lease",
		InputSchema: objSchema(map[string]any{
			"leaseId": strProp("Active leaseId"),
			"ttlSec":  intProp("New TTL in seconds (max 300)"),
		}, "leaseId"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			leaseID, _ := args["leaseId"].(string)
			ttl := intArg(args, "ttlSec", 60)
			lease, err, code := s.leases.Renew(leaseID, ttl)
			if err != nil {
				return mcpToolCallResult{}, &rpcError{Code: code, Message: err.Error()}
			}
			return toolOK("", lease), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_lease_release",
		Description: "Release an active write lease",
		InputSchema: objSchema(map[string]any{
			"leaseId": strProp("Active leaseId"),
		}, "leaseId"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			leaseID, _ := args["leaseId"].(string)
			if err := s.leases.Release(leaseID); err != nil {
				return mcpToolCallResult{}, &rpcError{Code: CodeLeaseConflict, Message: err.Error()}
			}
			return toolOK("", map[string]any{"released": true}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_lease_status",
		Description: "Inspect the current write-lease status",
		InputSchema: objSchema(map[string]any{}),
		Handler: func(_ context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
			return toolOK("", map[string]any{"lease": s.leases.Status()}), nil
		},
	})

	// --- Config tools ---
	s.registerTool(toolDef{
		Name:        "fw_config_get",
		Description: "Read the resolved fw.json configuration and its SHA-256 revision",
		InputSchema: objSchema(map[string]any{}),
		Handler: func(_ context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
			cfg, rev, err := s.currentConfig()
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			return toolOK(rev, cfg), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_config_set",
		Description: "Replace fw.json configuration with validation, safe flag allowlist, and optimistic locking",
		Mutates:     true,
		InputSchema: objSchema(map[string]any{
			"leaseId":          strProp("Active write leaseId"),
			"expectedRevision": strProp("Expected SHA-256 revision from fw_config_get"),
			"config":           map[string]any{"type": "object", "description": "Full fw.json config object"},
		}, "config"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			cur, rev, err := s.currentConfig()
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			if exp, _ := args["expectedRevision"].(string); exp != "" && exp != rev {
				return mcpToolCallResult{}, &rpcError{
					Code:    CodeOptimisticLockConflict,
					Message: fmt.Sprintf("expectedRevision %q does not match current %q", exp, rev),
				}
			}
			rawCfg, err := json.Marshal(args["config"])
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			next := cur
			dec := json.NewDecoder(strings.NewReader(string(rawCfg)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&next); err != nil {
				return toolErr("FW-MCP-CONFIG-INVALID", err.Error(), "Check fw.json v1 schema fields.", false, nil), nil
			}
			if err := config.Validate(next); err != nil {
				return toolErr("FW-MCP-CONFIG-INVALID", err.Error(), "Fix validation or unsafe build flag.", false, nil), nil
			}
			newRev, err := s.saveConfig(next)
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			return toolOK(newRev, next), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_config_patch",
		Description: "Merge a partial JSON patch onto fw.json with validation and optimistic locking",
		Mutates:     true,
		InputSchema: objSchema(map[string]any{
			"leaseId":          strProp("Active write leaseId"),
			"expectedRevision": strProp("Expected SHA-256 revision"),
			"patch":            map[string]any{"type": "object", "description": "Partial fw.json patch object"},
		}, "patch"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			cur, rev, err := s.currentConfig()
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			if exp, _ := args["expectedRevision"].(string); exp != "" && exp != rev {
				return mcpToolCallResult{}, &rpcError{
					Code:    CodeOptimisticLockConflict,
					Message: fmt.Sprintf("expectedRevision %q does not match current %q", exp, rev),
				}
			}
			rawPatch, err := json.Marshal(args["patch"])
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			next := cur
			dec := json.NewDecoder(strings.NewReader(string(rawPatch)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&next); err != nil {
				return toolErr("FW-MCP-CONFIG-INVALID", err.Error(), "Check patch fields against fw.json v1 schema.", false, nil), nil
			}
			newRev, err := s.saveConfig(next)
			if err != nil {
				return toolErr("FW-MCP-CONFIG-INVALID", err.Error(), "", false, nil), nil
			}
			return toolOK(newRev, next), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_config_reset",
		Description: "Reset fw.json to canonical v1.0 defaults",
		Mutates:     true,
		InputSchema: objSchema(map[string]any{
			"leaseId": strProp("Active write leaseId"),
		}),
		Handler: func(_ context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
			def := config.Default()
			rev, err := s.saveConfig(def)
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			return toolOK(rev, def), nil
		},
	})

	// --- Features & Flags ---
	s.registerTool(toolDef{
		Name:        "fw_feature_list",
		Description: "List runtime feature toggles and declared feature flags",
		InputSchema: objSchema(map[string]any{}),
		Handler: func(_ context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
			cfg, rev, err := s.currentConfig()
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			flags, _ := s.loadFlags()
			return toolOK(rev, map[string]any{"features": cfg.Features, "flags": flags}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_feature_enable",
		Description: "Enable a boolean feature in fw.json (preWasmStreamSwap, pwa, viewTransitions, hashMode)",
		Mutates:     true,
		InputSchema: objSchema(map[string]any{
			"leaseId": strProp("Active write leaseId"),
			"feature": strProp("Feature name"),
		}, "feature"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			feat, _ := args["feature"].(string)
			return s.setFeatureBool(feat, true)
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_feature_disable",
		Description: "Disable a boolean feature in fw.json",
		Mutates:     true,
		InputSchema: objSchema(map[string]any{
			"leaseId": strProp("Active write leaseId"),
			"feature": strProp("Feature name"),
		}, "feature"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			feat, _ := args["feature"].(string)
			return s.setFeatureBool(feat, false)
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_flag_create",
		Description: "Create a feature flag definition in .fw/flags.json",
		Mutates:     true,
		InputSchema: objSchema(map[string]any{
			"leaseId":     strProp("Active write leaseId"),
			"name":        strProp("Flag name"),
			"type":        strProp("Flag type (bool, string, number)"),
			"default":     map[string]any{"description": "Default flag value"},
			"description": strProp("Optional description"),
		}, "name", "type"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			name, _ := args["name"].(string)
			typ, _ := args["type"].(string)
			desc, _ := args["description"].(string)
			flags, err := s.loadFlags()
			if err != nil {
				return toolErr("FW-MCP-FLAGS", err.Error(), "", false, nil), nil
			}
			for _, f := range flags {
				if f.Name == name {
					return toolErr("FW-MCP-FLAG-EXISTS", fmt.Sprintf("flag %q already exists", name), "Use fw_flag_update.", false, nil), nil
				}
			}
			flags = append(flags, flagDef{Name: name, Type: typ, Default: args["default"], Description: desc})
			rev, err := s.saveFlags(flags)
			if err != nil {
				return toolErr("FW-MCP-FLAGS", err.Error(), "", false, nil), nil
			}
			return toolOK(rev, map[string]any{"flags": flags}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_flag_update",
		Description: "Update an existing feature flag in .fw/flags.json",
		Mutates:     true,
		InputSchema: objSchema(map[string]any{
			"leaseId":     strProp("Active write leaseId"),
			"name":        strProp("Flag name"),
			"default":     map[string]any{"description": "New default value"},
			"description": strProp("New description"),
		}, "name"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			name, _ := args["name"].(string)
			flags, err := s.loadFlags()
			if err != nil {
				return toolErr("FW-MCP-FLAGS", err.Error(), "", false, nil), nil
			}
			found := false
			for i := range flags {
				if flags[i].Name == name {
					if v, ok := args["default"]; ok {
						flags[i].Default = v
					}
					if d, ok := args["description"].(string); ok {
						flags[i].Description = d
					}
					found = true
					break
				}
			}
			if !found {
				return toolErr("FW-MCP-FLAG-NOT-FOUND", fmt.Sprintf("flag %q not found", name), "", false, nil), nil
			}
			rev, err := s.saveFlags(flags)
			if err != nil {
				return toolErr("FW-MCP-FLAGS", err.Error(), "", false, nil), nil
			}
			return toolOK(rev, map[string]any{"flags": flags}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_flag_delete",
		Description: "Delete a feature flag from .fw/flags.json",
		Mutates:     true,
		InputSchema: objSchema(map[string]any{
			"leaseId": strProp("Active write leaseId"),
			"name":    strProp("Flag name"),
		}, "name"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			name, _ := args["name"].(string)
			flags, err := s.loadFlags()
			if err != nil {
				return toolErr("FW-MCP-FLAGS", err.Error(), "", false, nil), nil
			}
			next := make([]flagDef, 0, len(flags))
			removed := false
			for _, f := range flags {
				if f.Name == name {
					removed = true
					continue
				}
				next = append(next, f)
			}
			if !removed {
				return toolErr("FW-MCP-FLAG-NOT-FOUND", fmt.Sprintf("flag %q not found", name), "", false, nil), nil
			}
			rev, err := s.saveFlags(next)
			if err != nil {
				return toolErr("FW-MCP-FLAGS", err.Error(), "", false, nil), nil
			}
			return toolOK(rev, map[string]any{"deleted": name}), nil
		},
	})

	// --- Build / Vet / Size / Test / Doctor / Jobs ---
	s.registerTool(toolDef{
		Name:        "fw_build",
		Description: "Build client Wasm bundle (supports profile=dev|release|tinygo and async=true)",
		InputSchema: objSchema(map[string]any{
			"profile":     strProp("dev, release, or tinygo"),
			"fastNoDwarf": boolProp("Add -ldflags=-w to dev builds (the --fast-no-dwarf flag); on js/wasm this does not strip the name section"),
			"async":       boolProp("Run build asynchronously and return jobId"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			cfg, _, err := s.currentConfig()
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			profile, _ := args["profile"].(string)
			fastNoDwarf, _ := args["fastNoDwarf"].(bool)
			run := func(runCtx context.Context) mcpToolCallResult {
				if twVet, vetErr := tools.RunTWVet(s.opts.ProjectDir); vetErr != nil {
					return toolErr("FW-VET-TW-CLASS", vetErr.Error(), "Fix invalid css/tw class tokens before building.", false, nil)
				} else if len(twVet.Diagnostics) > 0 {
					return toolErr("FW-VET-TW-CLASS", "invalid css/tw class token(s) detected", "Fix FW-VET-TW-CLASS diagnostics before building.", false, map[string]any{"diagnostics": twVet.Diagnostics})
				}
				res, err := builder.BuildWasm(runCtx, builder.BuildOptions{
					ProjectDir:  s.opts.ProjectDir,
					Config:      cfg,
					Profile:     builder.Profile(profile),
					FastNoDwarf: fastNoDwarf,
				})
				// The app server's output comes with the build, so a server that
				// panics on start is seen without reading the dev log (#161).
				server := s.serverOutput(runCtx, serverLogDefaultLines)
				if err != nil {
					return toolErr("FW-BUILD-FAILED", err.Error(), "Inspect diagnostics.", false, map[string]any{"diagnostics": res.Diagnostics, "server": server})
				}
				return toolOK("", buildOutput{BuildResult: res, Server: server}, res.Warnings...)
			}
			if async, _ := args["async"].(bool); async {
				job := s.startAsyncJob("fw_build", run)
				return toolOK("", job), nil
			}
			return run(ctx), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_build_report",
		Description: "Run go build -debug-actiongraph and return slowest compile actions",
		InputSchema: objSchema(map[string]any{}),
		Handler: func(ctx context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
			cfg, _, err := s.currentConfig()
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			rep, err := tools.RunBuildReport(ctx, s.opts.ProjectDir, cfg)
			if err != nil {
				return toolErr("FW-BUILDREPORT", err.Error(), "", false, nil), nil
			}
			return toolOK("", rep), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_vet",
		Description: "Run GoWebFrameWerks static AST checks",
		InputSchema: objSchema(map[string]any{}),
		Handler: func(_ context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
			rep, err := tools.RunVet(s.opts.ProjectDir)
			if err != nil {
				return toolErr("FW-VET", err.Error(), "", false, nil), nil
			}
			return toolOK("", rep), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_test_run",
		Description: "Run test lanes (unit, race, wasm, tinygo, hydration, browser, perf) with optional async=true. browser and perf run in managed browsers of the running dev server and fail without one. Failing testkit tests leave artifacts (failure.json, dom.html, session.fwreplay.json) under the returned artifactDir; fw_test_failures {runId} lists them",
		InputSchema: objSchema(map[string]any{
			"lanes": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"async": boolProp("Run tests asynchronously"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			cfg, _, err := s.currentConfig()
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			lanes := stringSliceArg(args, "lanes")
			run := func(runCtx context.Context) mcpToolCallResult {
				runID, dir := s.newTestRunDir()
				rep := tools.RunTestsWithOptions(runCtx, s.opts.ProjectDir, cfg, tools.TestOptions{Lanes: lanes, ArtifactDir: dir, Managed: RunManagedLane})
				rep.RunID, rep.ArtifactDir = runID, dir
				if err := writeTestRunRecord(dir, rep); err != nil {
					return toolErr("FW-MCP-TEST-RUN", err.Error(), "", false, nil)
				}
				return toolOK("", rep)
			}
			if async, _ := args["async"].(bool); async {
				job := s.startAsyncJob("fw_test_run", run)
				return toolOK("", job), nil
			}
			return run(ctx), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_size_analyze",
		Description: "Analyze Wasm binary size, heavy imports, size budgets, and the served CSS split by source (tokens, widgets, app globals, other; raw and gzip). The CSS split needs page: a dist directory or HTML file inside the project, or the URL of a running app. Without page, the result says what to pass and no CSS is measured (supports async=true)",
		InputSchema: objSchema(map[string]any{
			"wasmPath": strProp("Path to built .wasm file"),
			"page":     strProp("Dist directory or HTML file inside the project, or the http(s) URL of a running app, whose CSS is split by source"),
			"async":    boolProp("Run size analysis asynchronously"),
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			cfg, _, err := s.currentConfig()
			if err != nil {
				return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
			}
			wasmPath, _ := args["wasmPath"].(string)
			trimmedWasm := strings.TrimSpace(wasmPath)
			if trimmedWasm != "" {
				if strings.HasPrefix(trimmedWasm, "-") {
					return toolErr("FW-MCP-INVALID-ARGS", fmt.Sprintf("invalid wasmPath %q: cannot start with '-'", wasmPath), "Provide a valid .wasm file path inside the project directory.", false, nil), nil
				}
				resolvedWasm, _, pathErr := s.resolveProjectPath(wasmPath)
				if pathErr != nil {
					return toolErr("FW-MCP-PATH-ESCAPE", pathErr.Error(), "Provide a wasmPath inside the project directory.", false, nil), nil
				}
				wasmPath = resolvedWasm
			} else {
				wasmPath = ""
			}
			page, _ := args["page"].(string)
			page = strings.TrimSpace(page)
			if page != "" && !strings.HasPrefix(page, "http://") && !strings.HasPrefix(page, "https://") {
				resolvedPage, _, pathErr := s.resolveProjectPath(page)
				if pathErr != nil {
					return toolErr("FW-MCP-PATH-ESCAPE", pathErr.Error(), "Provide a page inside the project directory, or an http(s) URL.", false, nil), nil
				}
				page = resolvedPage
			}
			run := func(runCtx context.Context) mcpToolCallResult {
				rep, err := tools.AnalyzeSizeWithOptions(runCtx, s.effectiveProjectDir(), cfg, tools.SizeOptions{WasmPath: wasmPath, Page: page})
				if err != nil {
					return toolErr("FW-SIZE", err.Error(), "", false, nil)
				}
				return toolOK("", rep, rep.Warnings...)
			}
			if async, _ := args["async"].(bool); async {
				job := s.startAsyncJob("fw_size_analyze", run)
				return toolOK("", job), nil
			}
			return run(ctx), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_doctor",
		Description: "Check required and optional Go/Wasm toolchain dependencies",
		InputSchema: objSchema(map[string]any{}),
		Handler: func(ctx context.Context, _ map[string]any) (mcpToolCallResult, *rpcError) {
			return toolOK("", tools.RunDoctor(ctx)), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_job_status",
		Description: "Check status of an async MCP job",
		InputSchema: objSchema(map[string]any{
			"jobId": strProp("Job ID"),
		}, "jobId"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			id, _ := args["jobId"].(string)
			s.mu.Lock()
			job, ok := s.jobs[id]
			s.mu.Unlock()
			if !ok {
				return toolErr("FW-MCP-JOB-NOT-FOUND", fmt.Sprintf("unknown job %q", id), "", false, nil), nil
			}
			return toolOK("", job), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_job_cancel",
		Description: "Cancel a running async MCP job",
		InputSchema: objSchema(map[string]any{
			"jobId": strProp("Job ID"),
		}, "jobId"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			id, _ := args["jobId"].(string)
			s.mu.Lock()
			job, ok := s.jobs[id]
			if ok && job.cancel != nil {
				job.cancel()
				job.Status = "canceled"
				job.EndedAt = time.Now().UTC().Format(time.RFC3339)
			}
			s.mu.Unlock()
			if !ok {
				return toolErr("FW-MCP-JOB-NOT-FOUND", fmt.Sprintf("unknown job %q", id), "", false, nil), nil
			}
			return toolOK("", job), nil
		},
	})
}

func (s *Server) setFeatureBool(feature string, enabled bool) (mcpToolCallResult, *rpcError) {
	cfg, _, err := s.currentConfig()
	if err != nil {
		return toolErr("FW-MCP-CONFIG", err.Error(), "", false, nil), nil
	}
	switch feature {
	case "preWasmStreamSwap":
		cfg.Features.PreWasmStreamSwap = enabled
	case "pwa":
		cfg.Features.PWA = enabled
	case "viewTransitions":
		cfg.Features.ViewTransitions = enabled
	case "hashMode":
		cfg.Features.HashMode = enabled
		if enabled {
			cfg.Features.SSRMode = "csr"
		}
	default:
		return toolErr("FW-MCP-FEATURE-UNKNOWN", fmt.Sprintf("unknown feature %q", feature), "Valid: preWasmStreamSwap, pwa, viewTransitions, hashMode", false, nil), nil
	}
	rev, err := s.saveConfig(cfg)
	if err != nil {
		return toolErr("FW-MCP-CONFIG-INVALID", err.Error(), "", false, nil), nil
	}
	return toolOK(rev, cfg.Features), nil
}

func (s *Server) loadFlags() ([]flagDef, error) {
	root, err := s.openProjectRoot()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := root.ReadFile(".fw/flags.json")
	if err != nil {
		if os.IsNotExist(err) {
			return []flagDef{}, nil
		}
		return nil, err
	}
	var flags []flagDef
	if err := json.Unmarshal(data, &flags); err != nil {
		return nil, err
	}
	return flags, nil
}

func (s *Server) saveFlags(flags []flagDef) (string, error) {
	if s.opts.ProjectDir != "" {
		_ = os.MkdirAll(filepath.Join(s.opts.ProjectDir, ".fw"), 0o700)
	}
	root, err := s.openProjectRoot()
	if err != nil {
		return "", err
	}
	defer root.Close()
	_ = root.Mkdir(".fw", 0o700)
	b, err := json.MarshalIndent(flags, "", "  ")
	if err != nil {
		return "", err
	}
	b = append(b, '\n')
	f, err := root.OpenFile(".fw/flags.json", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return sha256Revision(b), nil
}

func (s *Server) startAsyncJob(tool string, fn func(ctx context.Context) mcpToolCallResult) *asyncJob {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	id := "job-" + hex.EncodeToString(raw[:])
	jobCtx, cancel := context.WithCancel(context.Background())
	job := &asyncJob{
		ID:        id,
		Tool:      tool,
		Status:    "running",
		StartedAt: time.Now().UTC().Format(time.RFC3339),
		cancel:    cancel,
	}
	s.mu.Lock()
	s.jobs[id] = job
	s.mu.Unlock()

	go func() {
		defer cancel()
		res := fn(jobCtx)
		s.mu.Lock()
		if job.Status == "running" {
			if res.IsError {
				job.Status = "failed"
			} else {
				job.Status = "completed"
			}
			job.Result = &res
			job.EndedAt = time.Now().UTC().Format(time.RFC3339)
		}
		s.mu.Unlock()
	}()
	return job
}

func objSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}
func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func intArg(args map[string]any, key string, def int) int {
	v, ok := args[key]
	if !ok {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	default:
		return def
	}
}

func stringSliceArg(args map[string]any, key string) []string {
	raw, ok := args[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}
