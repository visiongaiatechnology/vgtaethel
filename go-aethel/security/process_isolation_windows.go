//go:build windows

package security

// STATUS: DIAMANT VGT SUPREME

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	disableMaxPrivilege = 0x1
	luaToken            = 0x4

	// tokenIsRestrictedInformationClass is TOKEN_INFORMATION_CLASS.TokenIsRestricted as
	// defined by the Windows SDK (winnt.h). golang.org/x/sys/windows v0.47.0 does not
	// export this enum value, so the documented numeric value is used.
	//
	// It is 40, not 8: info class 8 is TokenType, and GetTokenInformation(8) returns
	// TokenPrimary (1) for every normal primary process token. Class 8 cannot
	// distinguish a restricted token from an unrestricted one and must not be used as
	// a restriction check. TokenHasRestrictions (21) and the advapi32 IsTokenRestricted
	// API agree with class 40 on this token.
	tokenIsRestrictedInformationClass uint32 = 40

	// ambientChildTokenAccess is the access the duplicated ambient token must grant for
	// os/exec to launch a child: CreateProcessAsUser requires TOKEN_ASSIGN_PRIMARY, and
	// DuplicateTokenEx requires TOKEN_DUPLICATE on the source token.
	ambientChildTokenAccess = windows.TOKEN_ASSIGN_PRIMARY | windows.TOKEN_DUPLICATE | windows.TOKEN_QUERY
)

var createRestrictedTokenProc = windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken")

type processJob struct {
	handle windows.Handle
}

func configureRestrictedProcess(cmd *exec.Cmd) error {
	var current windows.Token
	access := uint32(windows.TOKEN_DUPLICATE | windows.TOKEN_QUERY | windows.TOKEN_ASSIGN_PRIMARY)
	if err := windows.OpenProcessToken(windows.CurrentProcess(), access, &current); err != nil {
		return fmt.Errorf("process isolation: cannot open the current process token: %w", err)
	}
	defer current.Close()

	restricted, deriveErr := deriveRestrictedToken(current)
	if deriveErr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: windows.CREATE_NO_WINDOW,
			Token:         syscall.Token(restricted),
		}
		return nil
	}
	token, fallbackErr := alreadyRestrictedAmbientToken(current, deriveErr)
	if fallbackErr != nil {
		return fallbackErr
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
		Token:         syscall.Token(token),
	}
	return nil
}

// deriveRestrictedToken asks Windows for a new restricted token derived from current.
func deriveRestrictedToken(current windows.Token) (windows.Token, error) {
	var restricted windows.Token
	result, _, callErr := createRestrictedTokenProc.Call(
		uintptr(current), disableMaxPrivilege|luaToken, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&restricted)),
	)
	if result == 0 {
		if callErr == nil {
			return 0, errors.New("CreateRestrictedToken failed without a Windows error code")
		}
		return 0, fmt.Errorf("CreateRestrictedToken: %w", callErr)
	}
	if restricted == 0 {
		return 0, errors.New("CreateRestrictedToken reported success but returned no token handle")
	}
	return restricted, nil
}

// alreadyRestrictedAmbientToken builds the launch token for the narrow case where
// CreateRestrictedToken cannot derive a new restricted token because the ambient process
// token is itself already restricted. It returns a duplicate of that already-restricted
// primary token, so the child can never hold more authority than AETHEL itself. The
// caller owns the returned handle; releaseRestrictedProcess closes it.
//
// The fallback is reachable only when the ambient token was proven restricted. Every
// other failure of deriveRestrictedToken stays a hard, fail-closed error.
func alreadyRestrictedAmbientToken(current windows.Token, deriveErr error) (windows.Token, error) {
	ambientRestricted, queryErr := tokenIsRestricted(current)
	useAmbient, decisionErr := selectAlreadyRestrictedFallback(deriveErr, queryErr, ambientRestricted)
	if decisionErr != nil {
		return 0, decisionErr
	}
	if !useAmbient {
		// selectAlreadyRestrictedFallback never returns (false, nil). Keep the guard so a
		// future edit cannot silently launch with the ambient token without proof.
		return 0, fmt.Errorf("process isolation: refused implicit ambient-token fallback: %w: %w", ErrAmbientTokenAlreadyRestricted, deriveErr)
	}
	duplicate, err := duplicateAmbientRestrictedToken(current)
	if err != nil {
		return 0, fmt.Errorf("process isolation: ambient token is already restricted but no safe fallback launch token could be constructed: %w: %w", ErrAmbientTokenAlreadyRestricted, err)
	}
	return duplicate, nil
}

// selectAlreadyRestrictedFallback is the pure decision that gates the ambient-token
// fallback. It is only reached after deriveRestrictedToken failed. ambientRestricted is
// a measured fact about the real process token, injected here so the decision table can
// be unit-tested without faking Windows APIs.
//
// The fallback is permitted only when CreateRestrictedToken failed with
// ERROR_INVALID_PARAMETER, the restriction query succeeded, and the ambient token is
// provably restricted. Every other combination stays a hard, fail-closed error.
func selectAlreadyRestrictedFallback(deriveErr, queryErr error, ambientRestricted bool) (useAmbient bool, err error) {
	if deriveErr == nil {
		return false, errors.New("process isolation: ambient-token fallback requested without a restricted-token derivation failure")
	}
	if !errors.Is(deriveErr, windows.ERROR_INVALID_PARAMETER) {
		return false, fmt.Errorf("process isolation: restricted token derivation failed: %w", deriveErr)
	}
	if queryErr != nil {
		return false, fmt.Errorf("process isolation: restricted token derivation failed and the ambient token restriction state is unknown: %w: %w", deriveErr, queryErr)
	}
	if !ambientRestricted {
		return false, fmt.Errorf("process isolation: restricted token derivation failed and the ambient token is not restricted; refusing to launch a child with an unrestricted token: %w", deriveErr)
	}
	return true, nil
}

// tokenIsRestricted reports whether token contains restricted SIDs (is a restricted
// token). It queries TOKEN_INFORMATION_CLASS.TokenIsRestricted, which returns a BOOL.
func tokenIsRestricted(token windows.Token) (bool, error) {
	var restricted uint32
	var returned uint32
	size := uint32(unsafe.Sizeof(restricted))
	if err := windows.GetTokenInformation(token, tokenIsRestrictedInformationClass, (*byte)(unsafe.Pointer(&restricted)), size, &returned); err != nil {
		return false, fmt.Errorf("GetTokenInformation(TokenIsRestricted): %w", err)
	}
	if returned != size {
		return false, fmt.Errorf("GetTokenInformation(TokenIsRestricted) returned %d bytes, want %d", returned, size)
	}
	return restricted != 0, nil
}

// duplicateAmbientRestrictedToken duplicates the already-restricted primary token for
// the child. The duplicate is a primary token with the access rights CreateProcessAsUser
// needs; the caller owns the handle.
func duplicateAmbientRestrictedToken(current windows.Token) (windows.Token, error) {
	var duplicate windows.Token
	if err := windows.DuplicateTokenEx(current, uint32(ambientChildTokenAccess), nil, windows.SecurityImpersonation, windows.TokenPrimary, &duplicate); err != nil {
		return 0, fmt.Errorf("DuplicateTokenEx: %w", err)
	}
	if duplicate == 0 {
		return 0, errors.New("DuplicateTokenEx returned no token handle")
	}
	return duplicate, nil
}

func releaseRestrictedProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.SysProcAttr == nil || cmd.SysProcAttr.Token == 0 {
		return
	}
	_ = windows.CloseHandle(windows.Handle(cmd.SysProcAttr.Token))
	cmd.SysProcAttr.Token = 0
}

func attachProcessLimits(pid int, limits ProcessLimits) (*processJob, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	cleanup := func() { _ = windows.CloseHandle(job) }
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE |
		windows.JOB_OBJECT_LIMIT_DIE_ON_UNHANDLED_EXCEPTION |
		windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS |
		windows.JOB_OBJECT_LIMIT_PROCESS_TIME |
		windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
	info.BasicLimitInformation.PerProcessUserTimeLimit = requestDuration100Nanoseconds(limits.MaximumCPUTime)
	info.BasicLimitInformation.ActiveProcessLimit = limits.MaximumProcesses
	info.ProcessMemoryLimit = uintptr(limits.MemoryBytes)
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		cleanup()
		return nil, err
	}
	ui := windows.JOBOBJECT_BASIC_UI_RESTRICTIONS{UIRestrictionsClass: windows.JOB_OBJECT_UILIMIT_HANDLES | windows.JOB_OBJECT_UILIMIT_READCLIPBOARD | windows.JOB_OBJECT_UILIMIT_WRITECLIPBOARD | windows.JOB_OBJECT_UILIMIT_SYSTEMPARAMETERS | windows.JOB_OBJECT_UILIMIT_DESKTOP | windows.JOB_OBJECT_UILIMIT_DISPLAYSETTINGS | windows.JOB_OBJECT_UILIMIT_EXITWINDOWS | windows.JOB_OBJECT_UILIMIT_GLOBALATOMS}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectBasicUIRestrictions, uintptr(unsafe.Pointer(&ui)), uint32(unsafe.Sizeof(ui))); err != nil {
		cleanup()
		return nil, err
	}
	if pid <= 0 {
		cleanup()
		return nil, errors.New("process isolation requires a positive PID")
	}
	// #nosec G115 -- Windows PIDs are 32-bit; pid is validated positive above.
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		cleanup()
		return nil, err
	}
	defer windows.CloseHandle(process)
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		cleanup()
		return nil, err
	}
	return &processJob{handle: job}, nil
}

func requestDuration100Nanoseconds(value time.Duration) int64 {
	return int64(value / (100 * time.Nanosecond))
}

func (job *processJob) Close() error {
	if job == nil || job.handle == 0 {
		return nil
	}
	err := windows.CloseHandle(job.handle)
	job.handle = 0
	return err
}
