package main

// Static wiring test for the attachment-quota settings surface.
//
// The quota is enforced by sphere/attachments and validated/persisted by the HTTP settings
// handler; this test pins that the shared attachment panel actually reaches that surface. The
// panel only renders the editor when a host asks for the measured stats, and the Writer does
// (frontend/modules/sphere/apps/writer.js passes stats: true), so the surface is not inert.

import (
	"strings"
	"testing"
)

func TestAttachmentQuotaSettingsSurfaceIsWired(t *testing.T) {
	panel := readFrontendModule(t, "modules/sphere/attachment_section.js")
	for _, required := range []string{
		"/v1/sphere/attachments",
		"?quota=1",
		"method: 'PUT'",
		"quota_bytes",
		"min_quota_bytes",
		"max_quota_bytes",
		"KONTINGENT SPEICHERN",
		"KONTINGENT GESPEICHERT",
		"KONTINGENT NICHT GESPEICHERT",
		"KONTINGENT ÜBERSCHRITTEN",
		"SPEICHER:",
	} {
		if !strings.Contains(panel, required) {
			t.Fatalf("shared attachment panel is missing %q", required)
		}
	}
	if strings.Contains(panel, "innerHTML") {
		t.Fatal("shared attachment panel must not interpolate server data into markup")
	}
	if lines := strings.Count(panel, "\n") + 1; lines > 500 {
		t.Fatalf("modules/sphere/attachment_section.js is %d lines, above the 500-line rule", lines)
	}

	// The editor only renders when a host asks for the stats; the Writer is the host that does
	// (and has the maintenance button). This ties the surface to a reachable mount.
	writer := readFrontendModule(t, "modules/sphere/apps/writer.js")
	if !strings.Contains(writer, "stats: true") {
		t.Fatal("the Writer no longer mounts the attachment panel with stats, so the quota editor is unreachable")
	}
}
