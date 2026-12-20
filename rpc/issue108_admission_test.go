//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// countingBody counts Read calls so tests can prove a body was never touched.
type countingBody struct {
	reads atomic.Int32
	r     io.Reader
}

func (b *countingBody) Read(p []byte) (int, error) {
	b.reads.Add(1)
	return b.r.Read(p)
}

func (b *countingBody) Close() error { return nil }

type forbiddenErr struct{}

func (forbiddenErr) Error() string   { return "unauthorized" }
func (forbiddenErr) HTTPStatus() int { return http.StatusUnauthorized }

// isolateTempDir points the multipart spool directory at an empty t.TempDir
// and returns it.
func isolateTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, dir)
	}
	return dir
}

func dirEntries(t *testing.T, dir string) int {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	return len(ents)
}

// multipartBody builds a multipart body with one field and one file of size n.
func multipartBody(t *testing.T, field string, n int) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("owner", "alice"); err != nil {
		t.Fatal(err)
	}
	fw, err := mw.CreateFormFile(field, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(bytes.Repeat([]byte("x"), n)); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return mw.FormDataContentType(), buf.Bytes()
}

type issue108Case struct {
	name string
	// build returns the handler under test, its request path and the
	// Content-Type and body to send.
	build func(t *testing.T, admit func(context.Context, *http.Request) error, run func(context.Context, string) error) (h http.Handler, path string, ct string, body []byte)
}

func issue108Cases() []issue108Case {
	form := func(multipartForm bool) func(*testing.T, func(context.Context, *http.Request) error, func(context.Context, string) error) (http.Handler, string, string, []byte) {
		return func(t *testing.T, admit func(context.Context, *http.Request) error, run func(context.Context, string) error) (http.Handler, string, string, []byte) {
			reg := NewRegistry()
			proc := DefineForm[string, string]("issue108.form", WithFormMaxMemory(1))
			h := HandleForm(reg, proc, func(v map[string][]string) (string, error) {
				return strings.Join(v["owner"], ","), nil
			}, func(ctx context.Context, owner string) (string, error) {
				return owner, run(ctx, owner)
			}, WithFormAdmission(admit))
			if multipartForm {
				ct, body := multipartBody(t, "doc", 64<<10)
				return h, proc.Endpoint, ct, body
			}
			return h, proc.Endpoint, "application/x-www-form-urlencoded", []byte("owner=alice")
		}
	}
	return []issue108Case{
		{"form urlencoded", form(false)},
		{"form multipart", form(true)},
		{"upload", func(t *testing.T, admit func(context.Context, *http.Request) error, run func(context.Context, string) error) (http.Handler, string, string, []byte) {
			reg := NewRegistry()
			proc := UploadProc[string](reg, "issue108.upload", WithMaxUploadMemory(1))
			HandleUpload(reg, proc, func(ctx context.Context, f UploadedFile) (string, error) {
				return f.Fields["owner"], run(ctx, f.Fields["owner"])
			})
			ct, body := multipartBody(t, "file", 64<<10)
			return reg.HTTPHandler(WithUploadAdmission(admit)), "/_fw/rpc/" + proc.Name(), ct, body
		}},
	}
}

func newIssue108Request(ctx context.Context, path, ct string, body io.ReadCloser) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, nil).WithContext(ctx)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Accept", "application/json")
	req.Body = body
	req.ContentLength = -1
	return req
}

func TestIssue108AdmissionDenied(t *testing.T) {
	for _, tc := range issue108Cases() {
		for _, denial := range []struct {
			name string
			err  error
			want int
		}{
			{"plain error is 403", errors.New("denied"), http.StatusForbidden},
			{"HTTPStatus error picks status", forbiddenErr{}, http.StatusUnauthorized},
		} {
			t.Run(tc.name+"/"+denial.name, func(t *testing.T) {
				tmp := isolateTempDir(t)
				var admits, ran atomic.Int32
				h, path, ct, payload := tc.build(t, func(context.Context, *http.Request) error {
					admits.Add(1)
					return denial.err
				}, func(context.Context, string) error { ran.Add(1); return nil })
				body := &countingBody{r: bytes.NewReader(payload)}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, newIssue108Request(t.Context(), path, ct, body))
				if got, want := rec.Code, denial.want; got != want {
					t.Fatalf("status got %v, want %v (body %s)", got, want, rec.Body.String())
				}
				if got := body.reads.Load(); got != 0 {
					t.Fatalf("body reads got %v, want 0", got)
				}
				if got := dirEntries(t, tmp); got != 0 {
					t.Fatalf("temp entries got %v, want 0", got)
				}
				if got, want := admits.Load(), int32(1); got != want {
					t.Fatalf("admissions got %v, want %v", got, want)
				}
				if got := ran.Load(); got != 0 {
					t.Fatalf("handler ran %v times, want 0", got)
				}
			})
		}
	}
}

func TestIssue108AdmissionAllowedDecodesOnce(t *testing.T) {
	for _, tc := range issue108Cases() {
		t.Run(tc.name, func(t *testing.T) {
			var admits atomic.Int32
			var seen atomic.Value
			h, path, ct, payload := tc.build(t, func(_ context.Context, req *http.Request) error {
				admits.Add(1)
				if req.MultipartForm != nil || req.PostForm != nil {
					t.Error("body parsed before admission")
				}
				return nil
			}, func(_ context.Context, owner string) error {
				// Resource authorization sees the decoded value.
				seen.Store(owner)
				if owner != "alice" {
					return errors.New("not owner")
				}
				return nil
			})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, newIssue108Request(t.Context(), path, ct, io.NopCloser(bytes.NewReader(payload))))
			if got, want := rec.Code, http.StatusOK; got != want {
				t.Fatalf("status got %v, want %v (body %s)", got, want, rec.Body.String())
			}
			if got, want := seen.Load(), any("alice"); got != want {
				t.Fatalf("decoded value got %v, want %v", got, want)
			}
			if got, want := admits.Load(), int32(1); got != want {
				t.Fatalf("admissions got %v, want %v", got, want)
			}
		})
	}
}

func TestIssue108CancellationCleansSpooledFiles(t *testing.T) {
	for _, tc := range issue108Cases() {
		if tc.name == "form urlencoded" {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			tmp := isolateTempDir(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started := make(chan int)
			h, path, ct, payload := tc.build(t, func(context.Context, *http.Request) error { return nil },
				func(ctx context.Context, _ string) error {
					started <- dirEntries(t, tmp)
					<-ctx.Done()
					return ctx.Err()
				})
			done := make(chan struct{})
			go func() {
				defer close(done)
				h.ServeHTTP(httptest.NewRecorder(), newIssue108Request(ctx, path, ct, io.NopCloser(bytes.NewReader(payload))))
			}()
			if got := <-started; got == 0 {
				t.Fatalf("spooled files while handling got %v, want > 0", got)
			}
			cancel()
			<-done
			if got := dirEntries(t, tmp); got != 0 {
				t.Fatalf("temp entries after cancel got %v, want 0", got)
			}
		})
	}
}

func TestIssue108AdmissionRunsAfterOriginCheck(t *testing.T) {
	for _, tc := range issue108Cases() {
		t.Run(tc.name, func(t *testing.T) {
			var admits atomic.Int32
			h, path, ct, payload := tc.build(t, func(context.Context, *http.Request) error {
				admits.Add(1)
				return nil
			}, func(context.Context, string) error { return nil })
			body := &countingBody{r: bytes.NewReader(payload)}
			req := newIssue108Request(t.Context(), path, ct, body)
			req.Header.Set("Origin", "https://evil.example")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if got, want := rec.Code, http.StatusForbidden; got != want {
				t.Fatalf("status got %v, want %v", got, want)
			}
			if got := admits.Load(); got != 0 {
				t.Fatalf("admissions got %v, want 0 (origin check must reject first)", got)
			}
			if got := body.reads.Load(); got != 0 {
				t.Fatalf("body reads got %v, want 0", got)
			}
		})
	}
}

func TestIssue108Descriptor(t *testing.T) {
	reg := NewRegistry()
	form := DefineForm[string, string]("issue108.d.form", WithFormMaxBodyBytes(2048), WithFormMaxMemory(512))
	HandleForm(reg, form, func(map[string][]string) (string, error) { return "", nil },
		func(context.Context, string) (string, error) { return "", nil })
	RegisterUpload(reg, "issue108.d.up", func(context.Context, UploadedFile) (string, error) { return "", nil },
		WithMaxUploadBytes(4096), WithUploadField("avatar"), WithAllowedContentTypes("image/png", "image/*"))
	Handle(reg, Action[string, string](reg, "issue108.d.act"), func(context.Context, string) (string, error) { return "", nil })

	t.Run("form", func(t *testing.T) {
		d, ok := reg.Descriptor("issue108.d.form")
		if !ok {
			t.Fatal("form not found")
		}
		if d.Name() != "issue108.d.form" || !d.IsForm() || d.Kind() != KindAction {
			t.Fatalf("got name=%q form=%v kind=%v", d.Name(), d.IsForm(), d.Kind())
		}
		if d.MaxBodyBytes() != 2048 || d.MaxMultipartBytes() != 2048 || d.MaxMemory() != 512 {
			t.Fatalf("limits got %v/%v/%v, want 2048/2048/512", d.MaxBodyBytes(), d.MaxMultipartBytes(), d.MaxMemory())
		}
		want := []string{"application/x-www-form-urlencoded", "multipart/form-data"}
		if got := d.RequestContentTypes(); !slices.Equal(got, want) {
			t.Fatalf("content types got %v, want %v", got, want)
		}
		if got := d.FileContentTypes(); len(got) != 0 {
			t.Fatalf("file types got %v, want none", got)
		}
	})
	t.Run("upload", func(t *testing.T) {
		d, ok := reg.Descriptor("issue108.d.up")
		if !ok {
			t.Fatal("upload not found")
		}
		if d.Kind() != KindUpload || d.IsForm() || d.UploadField() != "avatar" || d.MaxBodyBytes() != 4096 {
			t.Fatalf("got kind=%v form=%v field=%q max=%v", d.Kind(), d.IsForm(), d.UploadField(), d.MaxBodyBytes())
		}
		if got, want := d.RequestContentTypes(), []string{"multipart/form-data"}; !slices.Equal(got, want) {
			t.Fatalf("content types got %v, want %v", got, want)
		}
		if got, want := d.FileContentTypes(), []string{"image/png", "image/*"}; !slices.Equal(got, want) {
			t.Fatalf("file types got %v, want %v", got, want)
		}
		// Returned slices are copies: mutating them must not change the registry.
		d.FileContentTypes()[0] = "evil/x"
		d2, _ := reg.Descriptor("issue108.d.up")
		if got := d2.FileContentTypes()[0]; got != "image/png" {
			t.Fatalf("registry mutated through descriptor: got %v", got)
		}
	})
	for _, name := range []string{"issue108.d.act", "issue108.d.missing", ""} {
		t.Run("not described "+name, func(t *testing.T) {
			if d, ok := reg.Descriptor(name); ok || d.Name() != "" {
				t.Fatalf("got %v, %v; want zero descriptor, false", d.Name(), ok)
			}
		})
	}
	var nilReg *Registry
	if _, ok := nilReg.Descriptor("x"); ok {
		t.Fatal("nil registry reported a descriptor")
	}
}
