//go:build !js || !wasm

package h

import "github.com/monstercameron/GoWebFrameWerks/internal/view"

func eventFiles(e Event) []EventFile {
	p, ok := e.data.RawVal.(view.EventFilesProvider)
	if !ok || p == nil {
		return nil
	}
	list := p.EventFileList()
	if len(list) == 0 {
		return nil
	}
	out := make([]EventFile, len(list))
	for i, f := range list {
		out[i] = EventFile{Name: f.Name, Type: f.Type, Size: f.Size, LastModified: f.LastModified, data: f.Data}
	}
	return out
}
