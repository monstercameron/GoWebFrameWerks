//go:build js && wasm

package main

import (
	"context"
	"encoding/base64"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

// mountOpenBlob mounts #218: files the app keeps in IndexedDB. The test puts
// them in window.__files; the page stores them, then reads one back after each
// press and opens or previews it.
func mountOpenBlob() {
	_ = app.Mount("#app", openBlobScenario)
}

func openBlobScenario(ctx context.Context) h.Node {
	files := js.Global().Get("__files")
	keys := js.Global().Get("Object").Call("keys", files)
	status := rx.New("storing")
	shown := rx.New(false)
	var preview device.File
	var db *idb.DB

	app.Go(ctx, func(ctx context.Context) {
		var err error
		db, err = idb.Open(ctx, "open-blob", idb.OpenOpts{Migrations: []idb.Migration{{
			Version: 1,
			Up:      func(u *idb.Upgrader) error { return u.CreateStore(idb.StoreSchema{Name: "files"}) },
		}}})
		for i := 0; err == nil && i < keys.Length(); i++ {
			key := keys.Index(i).String()
			var data []byte
			if data, err = base64.StdEncoding.DecodeString(files.Get(key).Get("b64").String()); err == nil {
				err = idb.Put(ctx, db, "files", key, data)
			}
		}
		if err != nil {
			status.Set("error: " + err.Error())
			return
		}
		status.Set("ready")
	})

	// load reads a file after the press, and then waits, as slow storage would.
	load := func(key string, wait time.Duration, use func(mimeType string, data []byte)) func(h.Event) {
		return func(h.Event) {
			status.Set("loading")
			app.Go(ctx, func(ctx context.Context) {
				data, _, err := idb.Get[[]byte](ctx, db, "files", key)
				if err != nil {
					status.Set("error: " + err.Error())
					return
				}
				<-time.After(wait)
				use(files.Get(key).Get("type").String(), data)
			})
		}
	}
	rows := make([]h.Item, 0, keys.Length())
	for i := range keys.Length() {
		key := keys.Index(i).String()
		rows = append(rows, h.Div(
			h.Button(h.TestID("open-"+key), h.T("open "+key), h.OnClick(load(key, time.Second, func(mimeType string, data []byte) {
				if err := device.OpenBlob(ctx, key, mimeType, data); err != nil {
					status.Set(err.Error())
					return
				}
				status.Set("opened")
			}))),
			h.Button(h.TestID("show-"+key), h.T("show "+key), h.OnClick(load(key, 0, func(mimeType string, data []byte) {
				preview = device.NewMemoryFile(key, mimeType, data)
				shown.Set(true)
				status.Set("shown")
			}))),
		))
	}
	return h.Div(
		h.Div(h.TestID("status"), h.Text(status.Get)),
		h.Div(rows...),
		h.Button(h.TestID("hide"), h.T("hide"), h.OnClick(func(h.Event) { shown.Set(false) })),
		h.If(shown.Get, func(ctx context.Context) h.Node {
			return h.ImagePreview(preview.PreviewURL(ctx), "stored picture", h.ImageItems(h.TestID("preview")))
		}),
	)
}
