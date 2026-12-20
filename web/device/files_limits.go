package device

import (
	"errors"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// ErrFileLimit is matched by errors.Is for the error FilesFromDropWith returns
// when it rejects at least one file.
var ErrFileLimit = errors.New("device: files exceed the configured limits")

// FileLimits caps what FilesFromDropWith accepts. A zero field means no limit.
type FileLimits struct {
	// MaxFiles is the most files accepted; later files are rejected.
	MaxFiles int
	// MaxFileSize is the largest accepted File.Size in bytes.
	MaxFileSize int64
	// MaxTotalSize is the most bytes accepted across all files.
	MaxTotalSize int64
}

// RejectReason says which limit a file broke.
type RejectReason string

const (
	// RejectTooMany marks a file past FileLimits.MaxFiles.
	RejectTooMany RejectReason = "too-many-files"
	// RejectTooLarge marks a file larger than FileLimits.MaxFileSize.
	RejectTooLarge RejectReason = "file-too-large"
	// RejectTotalTooLarge marks a file that would push the accepted total past
	// FileLimits.MaxTotalSize.
	RejectTotalTooLarge RejectReason = "total-too-large"
)

// FileRejection is one file FilesFromDropWith refused and why.
type FileRejection struct {
	File   File
	Reason RejectReason
}

// FileLimitError reports every file a FilesFromDropWith call rejected, in the
// order the browser delivered them. It matches ErrFileLimit with errors.Is.
type FileLimitError struct {
	Rejected []FileRejection
}

// Error implements error.
func (e *FileLimitError) Error() string {
	return "device: " + strconv.Itoa(len(e.Rejected)) + " dropped file(s) rejected by the configured limits"
}

// Is reports whether target is ErrFileLimit.
func (e *FileLimitError) Is(target error) bool { return target == ErrFileLimit }

// FilesFromDropWith is FilesFromDrop with limits. It returns the accepted files
// in order, and, when any file broke a limit, a *FileLimitError that lists each
// rejected file with its reason; nothing is dropped silently. A file is checked
// against MaxFileSize, then MaxFiles, then MaxTotalSize, and a rejected file
// does not count toward the total. A zero FileLimits accepts everything.
func FilesFromDropWith(ev h.Event, limits FileLimits) ([]File, error) {
	return applyFileLimits(FilesFromDrop(ev), limits)
}

func applyFileLimits(files []File, limits FileLimits) ([]File, error) {
	if len(files) == 0 {
		return nil, nil
	}
	accepted := make([]File, 0, len(files))
	var rejected []FileRejection
	var total int64
	for _, f := range files {
		switch {
		case limits.MaxFileSize > 0 && f.Size > limits.MaxFileSize:
			rejected = append(rejected, FileRejection{File: f, Reason: RejectTooLarge})
		case limits.MaxFiles > 0 && len(accepted) >= limits.MaxFiles:
			rejected = append(rejected, FileRejection{File: f, Reason: RejectTooMany})
		case limits.MaxTotalSize > 0 && total+f.Size > limits.MaxTotalSize:
			rejected = append(rejected, FileRejection{File: f, Reason: RejectTotalTooLarge})
		default:
			accepted = append(accepted, f)
			total += f.Size
		}
	}
	if len(accepted) == 0 {
		accepted = nil
	}
	if len(rejected) > 0 {
		return accepted, &FileLimitError{Rejected: rejected}
	}
	return accepted, nil
}
