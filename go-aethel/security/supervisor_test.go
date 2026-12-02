package security

import (
	"bytes"
	"io"
	"log"
	"strings"
	"testing"
)

// silenceFaultLog keeps the deliberate faults of these tests out of the build
// output. The diagnostic path itself is asserted in
// TestBackgroundFaultRecoveryIsDiagnosable.
func silenceFaultLog(t *testing.T) {
	t.Helper()
	previous := log.Writer()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(previous) })
}

func TestProtectBackgroundTaskContainsPanic(t *testing.T) {
	silenceFaultLog(t)
	executed := false
	ProtectBackgroundTask("test.worker", func() {
		executed = true
		panic("simulated worker defect")
	})
	if !executed {
		t.Fatal("the worker body did not run")
	}
	if !activityLogged("BACKGROUND_FAULT", "test.worker") {
		t.Fatal("the contained fault was not recorded in the kernel log")
	}
}

func TestProtectBackgroundTaskDoesNotSwallowNormalCompletion(t *testing.T) {
	ProtectBackgroundTask("test.clean", func() {})
	if activityLogged("BACKGROUND_FAULT", "test.clean") {
		t.Fatal("a clean worker was reported as faulty")
	}
	if fault := CaptureBackgroundFault("test.clean", func() {}); fault != nil {
		t.Fatalf("clean worker returned a fault: %v", fault)
	}
	// A nil worker is a programming shortcut, never a fault.
	ProtectBackgroundTask("test.nil", nil)
	if fault := CaptureBackgroundFault("test.nil", nil); fault != nil {
		t.Fatalf("nil worker returned a fault: %v", fault)
	}
}

func TestCaptureBackgroundFaultReportsPanicAsError(t *testing.T) {
	silenceFaultLog(t)
	fault := CaptureBackgroundFault("test.capture", func() { panic("captured defect") })
	if fault == nil {
		t.Fatal("a panicking worker reported no fault")
	}
	if !strings.Contains(fault.Error(), "test.capture") || !strings.Contains(fault.Error(), "captured defect") {
		t.Fatalf("fault does not identify the worker and cause: %v", fault)
	}
	if !activityLogged("BACKGROUND_FAULT", "test.capture") {
		t.Fatal("the captured fault was not recorded in the kernel log")
	}
}

func TestBackgroundFaultDetailIsBoundedAndSingleLine(t *testing.T) {
	silenceFaultLog(t)
	long := strings.Repeat("detail ", 200)
	fault := CaptureBackgroundFault("test.bounded", func() { panic(long) })
	if fault == nil {
		t.Fatal("expected a fault")
	}
	message := fault.Error()
	if strings.Contains(message, "\n") {
		t.Fatalf("fault detail is not single-line: %q", message)
	}
	if len(message) > maximumBackgroundFaultDetail+120 {
		t.Fatalf("fault detail is unbounded: %d bytes", len(message))
	}
}

func TestBackgroundFaultRecoveryIsDiagnosable(t *testing.T) {
	var buffer bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&buffer)
	t.Cleanup(func() { log.SetOutput(previous) })

	ProtectBackgroundTask("test.stack", func() { panic("diagnosable") })
	if !strings.Contains(buffer.String(), "BACKGROUND-FAULT") {
		t.Fatal("the local log does not report the fault")
	}
	if !strings.Contains(buffer.String(), "goroutine") {
		t.Fatal("the local log carries no stack for diagnosis")
	}
	if buffer.Len() > 8000 {
		t.Fatalf("the fault report is unbounded: %d bytes", buffer.Len())
	}
}

// activityLogged reports whether the kernel activity log holds an entry for the
// given operation and target.
func activityLogged(op, target string) bool {
	entries := KernelLogs()
	for _, entry := range entries {
		if entry.Op == op && strings.Contains(entry.Target, target) {
			return true
		}
	}
	return false
}
