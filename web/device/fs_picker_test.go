package device_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

type savedFileRecord struct {
	Data []byte
	Opts device.SaveFileOptions
}

type mockFilePickerProvider struct {
	mu sync.Mutex

	openFiles    []device.PickedFile
	openErr      error
	openCalls    int
	lastOpenOpts device.OpenFileOptions

	saveErr   error
	saveCalls int
	saved     []savedFileRecord
}

func (m *mockFilePickerProvider) OpenFile(_ context.Context, opts device.OpenFileOptions) ([]device.PickedFile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.openCalls++
	m.lastOpenOpts = opts
	if m.openErr != nil {
		return nil, m.openErr
	}
	out := make([]device.PickedFile, len(m.openFiles))
	copy(out, m.openFiles)
	return out, nil
}

func (m *mockFilePickerProvider) SaveFile(_ context.Context, data []byte, opts device.SaveFileOptions) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saveCalls++
	if m.saveErr != nil {
		return m.saveErr
	}
	var cp []byte
	if len(data) > 0 {
		cp = make([]byte, len(data))
		copy(cp, data)
	}
	m.saved = append(m.saved, savedFileRecord{Data: cp, Opts: opts})
	return nil
}

func TestSupportsFileSystemAccessNative(t *testing.T) {
	if isWasmTarget() {
		return
	}
	if device.SupportsFileSystemAccess() {
		t.Fatal("SupportsFileSystemAccess() = true on native, want false")
	}
}

func TestFilePickerUnavailableWithoutProvider(t *testing.T) {
	if isWasmTarget() {
		return
	}
	ctx := context.Background()

	if files, err := device.OpenFile(ctx, device.OpenFileOptions{}); !errors.Is(err, device.ErrUnavailable) || len(files) != 0 {
		t.Fatalf("OpenFile(unmocked) = (%+v, %v), want (nil, ErrUnavailable)", files, err)
	}
	if err := device.SaveFile(ctx, []byte("hello"), device.SaveFileOptions{SuggestedName: "a.txt"}); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("SaveFile(unmocked) error = %v, want ErrUnavailable", err)
	}

	// Nil context is treated as context.Background().
	if _, err := device.OpenFile(nil, device.OpenFileOptions{}); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("OpenFile(nil) error = %v, want ErrUnavailable", err)
	}
	if err := device.SaveFile(nil, []byte("x"), device.SaveFileOptions{}); !errors.Is(err, device.ErrUnavailable) {
		t.Fatalf("SaveFile(nil) error = %v, want ErrUnavailable", err)
	}
}

func TestFilePickerContextCancellation(t *testing.T) {
	mock := &mockFilePickerProvider{
		openFiles: []device.PickedFile{{Name: "ok.txt", Type: "text/plain", Size: 2, Data: []byte("ok")}},
	}
	canceled, cancel := context.WithCancel(device.WithFilePickerProvider(context.Background(), mock))
	cancel()

	if _, err := device.OpenFile(canceled, device.OpenFileOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("OpenFile(canceled) error = %v, want context.Canceled", err)
	}
	if err := device.SaveFile(canceled, []byte("hello"), device.SaveFileOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("SaveFile(canceled) error = %v, want context.Canceled", err)
	}
	if mock.openCalls != 0 || mock.saveCalls != 0 {
		t.Fatalf("canceled context should short-circuit provider: openCalls=%d saveCalls=%d", mock.openCalls, mock.saveCalls)
	}
}

func TestOpenFileWithProvider(t *testing.T) {
	fixture := []byte(`{"ok":true}`)
	mock := &mockFilePickerProvider{
		openFiles: []device.PickedFile{
			{Name: "config.json", Type: "application/json", Data: fixture},
			{Name: "notes.txt", Type: "text/plain", Size: 5, Data: []byte("hello")},
		},
	}

	// Passing nil ctx to WithFilePickerProvider must work cleanly.
	ctx := device.WithFilePickerProvider(nil, mock)

	opts := device.OpenFileOptions{
		Multiple: true,
		Accept: []device.FilePickerAccept{
			{Description: "JSON", MIMEType: "application/json", Extensions: []string{".json"}},
		},
		MaxBytes: 1024,
	}
	files, err := device.OpenFile(ctx, opts)
	if err != nil {
		t.Fatalf("OpenFile() error = %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("len(files) = %d, want 2", len(files))
	}
	if !mock.lastOpenOpts.Multiple || mock.lastOpenOpts.MaxBytes != 1024 || len(mock.lastOpenOpts.Accept) != 1 {
		t.Fatalf("provider received unexpected opts: %+v", mock.lastOpenOpts)
	}
	if files[0].Name != "config.json" || files[0].Type != "application/json" || files[0].Size != int64(len(fixture)) || string(files[0].Data) != string(fixture) {
		t.Fatalf("files[0] = %+v, unexpected", files[0])
	}
	if files[1].Name != "notes.txt" || files[1].Size != 5 || string(files[1].Data) != "hello" {
		t.Fatalf("files[1] = %+v, unexpected", files[1])
	}

	// Mutating returned slice must not mutate provider fixture.
	files[0].Data[0] = 'X'
	if fixture[0] != '{' {
		t.Fatalf("OpenFile returned aliased data slice: fixture=%q", string(fixture))
	}

	// Overriding provider with nil clears it back to ErrUnavailable on native.
	if !isWasmTarget() {
		cleared := device.WithFilePickerProvider(ctx, nil)
		if _, err := device.OpenFile(cleared, device.OpenFileOptions{}); !errors.Is(err, device.ErrUnavailable) {
			t.Fatalf("OpenFile(cleared provider) error = %v, want ErrUnavailable", err)
		}
	}
}

func TestOpenFileMaxBytesEnforcement(t *testing.T) {
	cases := []struct {
		name     string
		files    []device.PickedFile
		maxBytes int64
		wantErr  error
	}{
		{
			name: "exact_limit_allowed",
			files: []device.PickedFile{
				{Name: "exact.bin", Size: 4, Data: []byte("abcd")},
			},
			maxBytes: 4,
			wantErr:  nil,
		},
		{
			name: "data_exceeds_limit",
			files: []device.PickedFile{
				{Name: "big.bin", Data: []byte("abcde")},
			},
			maxBytes: 4,
			wantErr:  device.ErrPickerTooLarge,
		},
		{
			name: "declared_size_exceeds_limit",
			files: []device.PickedFile{
				{Name: "huge.bin", Size: 10000},
			},
			maxBytes: 4096,
			wantErr:  device.ErrPickerTooLarge,
		},
		{
			name: "second_file_exceeds_limit",
			files: []device.PickedFile{
				{Name: "small.txt", Size: 2, Data: []byte("ok")},
				{Name: "too_big.txt", Size: 6, Data: []byte("123456")},
			},
			maxBytes: 5,
			wantErr:  device.ErrPickerTooLarge,
		},
		{
			name: "zero_max_bytes_unlimited",
			files: []device.PickedFile{
				{Name: "any.bin", Size: 1024 * 1024, Data: []byte("payload")},
			},
			maxBytes: 0,
			wantErr:  nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockFilePickerProvider{openFiles: tc.files}
			ctx := device.WithFilePickerProvider(context.Background(), mock)
			got, err := device.OpenFile(ctx, device.OpenFileOptions{
				Multiple: len(tc.files) > 1,
				MaxBytes: tc.maxBytes,
			})
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("OpenFile() error = %v, want %v", err, tc.wantErr)
				}
				if got != nil {
					t.Fatalf("OpenFile() files = %+v, want nil on error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("OpenFile() unexpected error = %v", err)
			}
			if len(got) != len(tc.files) {
				t.Fatalf("len(got) = %d, want %d", len(got), len(tc.files))
			}
		})
	}
}

func TestSaveFileWithProvider(t *testing.T) {
	mock := &mockFilePickerProvider{}
	ctx := device.WithFilePickerProvider(context.Background(), mock)

	payload := []byte("col1,col2\n1,2\n")
	opts := device.SaveFileOptions{
		SuggestedName: "export.csv",
		MIMEType:      "text/csv",
		Accept: []device.FilePickerAccept{
			{Description: "CSV Files", MIMEType: "text/csv", Extensions: []string{".csv"}},
		},
	}
	if err := device.SaveFile(ctx, payload, opts); err != nil {
		t.Fatalf("SaveFile() error = %v", err)
	}
	// Mutating caller slice must not mutate saved copy.
	payload[0] = 'X'

	if len(mock.saved) != 1 {
		t.Fatalf("len(mock.saved) = %d, want 1", len(mock.saved))
	}
	rec := mock.saved[0]
	if string(rec.Data) != "col1,col2\n1,2\n" {
		t.Fatalf("saved data = %q, want %q", string(rec.Data), "col1,col2\n1,2\n")
	}
	if rec.Opts.SuggestedName != "export.csv" || rec.Opts.MIMEType != "text/csv" || len(rec.Opts.Accept) != 1 {
		t.Fatalf("saved opts = %+v, unexpected", rec.Opts)
	}

	// Empty payload saves cleanly.
	if err := device.SaveFile(ctx, nil, device.SaveFileOptions{SuggestedName: "empty.bin"}); err != nil {
		t.Fatalf("SaveFile(nil) error = %v", err)
	}
	if len(mock.saved) != 2 || len(mock.saved[1].Data) != 0 {
		t.Fatalf("mock.saved[1] = %+v, want empty data", mock.saved[1])
	}
}

func TestFilePickerCancelledError(t *testing.T) {
	mock := &mockFilePickerProvider{
		openErr: device.ErrPickerCancelled,
		saveErr: device.ErrPickerCancelled,
	}
	ctx := device.WithFilePickerProvider(context.Background(), mock)

	if files, err := device.OpenFile(ctx, device.OpenFileOptions{}); !errors.Is(err, device.ErrPickerCancelled) || files != nil {
		t.Fatalf("OpenFile(cancelled) = (%+v, %v), want (nil, ErrPickerCancelled)", files, err)
	}
	if err := device.SaveFile(ctx, []byte("data"), device.SaveFileOptions{SuggestedName: "a.txt"}); !errors.Is(err, device.ErrPickerCancelled) {
		t.Fatalf("SaveFile(cancelled) error = %v, want ErrPickerCancelled", err)
	}
}

func TestFormatAcceptAttribute(t *testing.T) {
	cases := []struct {
		name   string
		accept []device.FilePickerAccept
		want   string
	}{
		{
			name:   "nil",
			accept: nil,
			want:   "",
		},
		{
			name:   "empty_entries",
			accept: []device.FilePickerAccept{{Description: "Empty", MIMEType: "  ", Extensions: []string{"", ".", "*"}}},
			want:   "",
		},
		{
			name: "single_mime_and_extensions",
			accept: []device.FilePickerAccept{
				{Description: "JSON", MIMEType: "application/json", Extensions: []string{".json", "jsonl"}},
			},
			want: "application/json,.json,.jsonl",
		},
		{
			name: "wildcard_and_parameters_and_dedup",
			accept: []device.FilePickerAccept{
				{Description: "Images", MIMEType: " image/png; charset=binary ", Extensions: []string{"*.png", ".PNG", " jpg "}},
				{Description: "Duplicate", MIMEType: "IMAGE/PNG", Extensions: []string{".jpg", ".webp"}},
			},
			want: "image/png,.png,.jpg,.webp",
		},
		{
			name: "extensions_only",
			accept: []device.FilePickerAccept{
				{Description: "Markdown", Extensions: []string{"md", ".markdown"}},
			},
			want: ".md,.markdown",
		},
		{
			name: "mime_only",
			accept: []device.FilePickerAccept{
				{Description: "All Images", MIMEType: "image/*"},
			},
			want: "image/*",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := device.FormatAcceptAttribute(tc.accept); got != tc.want {
				t.Fatalf("FormatAcceptAttribute(%+v) = %q, want %q", tc.accept, got, tc.want)
			}
		})
	}
}
