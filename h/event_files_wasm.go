//go:build js && wasm

package h

import "syscall/js"

func eventFiles(e Event) []EventFile {
	ev, ok := e.Raw()
	if !ok || ev.Type() != js.TypeObject {
		return nil
	}
	var list js.Value
	for _, src := range [...][2]string{{"dataTransfer", "files"}, {"clipboardData", "files"}, {"target", "files"}} {
		holder := ev.Get(src[0])
		if holder.Type() != js.TypeObject {
			continue
		}
		list = holder.Get(src[1])
		if list.Type() == js.TypeObject {
			break
		}
	}
	if list.Type() != js.TypeObject || list.Get("length").Type() != js.TypeNumber {
		return nil
	}
	n := list.Get("length").Int()
	if n <= 0 {
		return nil
	}
	out := make([]EventFile, 0, n)
	for i := 0; i < n; i++ {
		item := list.Index(i)
		if item.Type() != js.TypeObject {
			continue
		}
		out = append(out, EventFile{
			Name:         item.Get("name").String(),
			Type:         item.Get("type").String(),
			Size:         int64(item.Get("size").Float()),
			LastModified: int64(item.Get("lastModified").Float()),
			blob:         item,
		})
	}
	return out
}
