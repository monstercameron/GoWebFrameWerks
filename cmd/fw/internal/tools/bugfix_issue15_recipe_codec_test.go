package tools

import (
	"strings"
	"testing"
)

// TestBugfixIssue15SyncedRecipeCodecName covers #15 item 14: the synced
// collection recipe must not declare <Type>Codec, which the CRUD scaffold
// already declares, so both can live in one package.
func TestBugfixIssue15SyncedRecipeCodecName(t *testing.T) {
	files, err := renderRecipeFiles("synced-collection", "tasks", "Task", "Task", "task")
	if err != nil {
		t.Fatalf("renderRecipeFiles: %v", err)
	}
	var all strings.Builder
	for _, body := range files {
		all.WriteString(body)
	}
	src := all.String()
	if strings.Contains(src, "var TaskCodec ") {
		t.Fatalf("synced recipe declares TaskCodec, which collides with the CRUD scaffold")
	}
	if !strings.Contains(src, "var TaskRecordCodec ") {
		t.Fatalf("synced recipe does not declare TaskRecordCodec")
	}
}
