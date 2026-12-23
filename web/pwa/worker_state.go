package pwa

import "errors"

// ErrUpdateReplaced indicates that the waiting service worker was discarded
// before it took over, for example because the registration was removed.
var ErrUpdateReplaced = errors.New("pwa: the waiting service worker was discarded before it took over")

// WorkerPhase is the step of the newest service worker of a registration.
type WorkerPhase uint8

const (
	// WorkerNone means that the registration has no worker, as after Unregister.
	WorkerNone WorkerPhase = iota
	// WorkerInstalling means that a worker is downloading its files.
	WorkerInstalling
	// WorkerWaiting means that a new version is stored and waits for ApplyUpdate.
	WorkerWaiting
	// WorkerActive means that the newest known version is running.
	WorkerActive
	// WorkerFailed means that the newest version could not be installed. An older
	// version that was running keeps running.
	WorkerFailed
)

// String returns the lower-case name of p, such as "waiting".
func (p WorkerPhase) String() string {
	switch p {
	case WorkerNone:
		return "none"
	case WorkerInstalling:
		return "installing"
	case WorkerWaiting:
		return "waiting"
	case WorkerActive:
		return "active"
	case WorkerFailed:
		return "failed"
	}
	return "unknown"
}

// WorkerState is what a Registration knows about its newest service worker.
type WorkerState struct {
	Phase WorkerPhase
	// Reason says in English why the installation failed, such as a full disk or
	// a wrong SHA-256. The worker's own words can follow the phase a moment later,
	// as another change of the state. It is "" in every other phase.
	Reason string
}
