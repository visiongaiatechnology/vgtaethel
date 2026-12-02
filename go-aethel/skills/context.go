package skills

import (
	"errors"
	"time"

	"go-aethel/intelligence"
	"go-aethel/osint"
	"go-aethel/personal"
	"go-aethel/security"
)

type skillsState struct {
	intelSources     *intelligence.IntelligenceSourceRegistry
	personal         *personal.PersonalStore
	intelMonitor     *osint.GlobalWatchMonitor
	intel            *intelligence.IntelligenceStore
	osint            *osint.OSINTEngine
	GetMounts        func() []security.MountGrant
	AddMount         func(dir string, access security.MountAccess, duration time.Duration) error
	MountAllows      func(path string, access security.MountAccess) bool
	RecordFileChange func(path string, added, removed int)
}

var state *skillsState

// recordFileChange reports a write to the diff panel.
//
// state and its RecordFileChange callback are both optional: they are wired during
// boot. A write that happens before that — or in a runtime where the callback was
// never supplied — must not panic. The file has already been written by the time this
// is called, so raising here would discard a successful result and abort the agent
// run, which is precisely the failure the operator reported.
func recordFileChange(path string, added, removed int) {
	if state == nil || state.RecordFileChange == nil {
		return
	}
	state.RecordFileChange(path, added, removed)
}

func InitState(
	intelSourcesRegistry *intelligence.IntelligenceSourceRegistry,
	personalStore *personal.PersonalStore,
	intelMonitorMonitor *osint.GlobalWatchMonitor,
	intelStore *intelligence.IntelligenceStore,
	osintEngine *osint.OSINTEngine,
	getMountsFn func() []security.MountGrant,
	addMountFn func(dir string, access security.MountAccess, duration time.Duration) error,
	mountAllowsFn func(path string, access security.MountAccess) bool,
	recordFileChangeFn func(path string, added, removed int),
) {
	state = &skillsState{
		intelSources:     intelSourcesRegistry,
		personal:         personalStore,
		intelMonitor:     intelMonitorMonitor,
		intel:            intelStore,
		osint:            osintEngine,
		GetMounts:        getMountsFn,
		AddMount:         addMountFn,
		MountAllows:      mountAllowsFn,
		RecordFileChange: recordFileChangeFn,
	}
}

// addMount grants a workspace mount for a bounded duration.
//
// Mounting is a privileged operation, so an uninitialised runtime fails closed with
// an error instead of dereferencing a nil callback. state.AddMount was called
// unguarded from the mount skill, which would panic before the operator saw a
// reason.
func addMount(dir string, access security.MountAccess, duration time.Duration) error {
	if state == nil || state.AddMount == nil {
		return errors.New("mount authority is not available in this runtime")
	}
	return state.AddMount(dir, access, duration)
}

// getMounts lists the active mounts, tolerating an uninitialised runtime.
func getMounts() []security.MountGrant {
	if state == nil || state.GetMounts == nil {
		return nil
	}
	return state.GetMounts()
}
