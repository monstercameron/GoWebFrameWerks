package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// RunReplay runs fw_replay_run in-process for `fw replay run`. args are the tool
// arguments. It returns the tool's data on success, or an error carrying the
// tool's failure code, so the CLI reports exactly what the tool reports.
func RunReplay(ctx context.Context, projectDir string, args map[string]any) (map[string]any, error) {
	srv := New(Options{ProjectDir: projectDir})
	srv.registerReplayTools()
	td, ok := srv.tools["fw_replay_run"]
	if !ok {
		return nil, errors.New("fw_replay_run is not registered")
	}
	res, rpcErr := td.Handler(ctx, args)
	if rpcErr != nil {
		return nil, errors.New(rpcErr.Message)
	}
	if len(res.Content) == 0 {
		return nil, errors.New("fw_replay_run returned no result")
	}
	var env struct {
		OK      bool           `json:"ok"`
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &env); err != nil {
		return nil, fmt.Errorf("decode fw_replay_run result: %w", err)
	}
	if !env.OK {
		return nil, fmt.Errorf("%s: %s", env.Code, env.Message)
	}
	return env.Data, nil
}
