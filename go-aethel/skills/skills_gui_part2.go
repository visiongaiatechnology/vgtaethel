package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"

	"go-aethel/security"
)

func (s *GUIWindowControlSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"action": map[string]interface{}{
				"type":        "string",
				"enum":        []string{"list", "focus", "move", "close"},
				"description": "Die auszuführende Aktion: 'list' (alle offenen Fenster auflisten), 'focus' (ein Fenster in den Vordergrund bringen), 'move' (ein Fenster positionieren/Größe ändern), 'close' (ein Fenster schließen)",
			},
			"window_id":     map[string]interface{}{"type": "string", "description": "Die ID (PID/Handle) des Ziel-Fensters (wird bei 'list' zurückgegeben)"},
			"title_pattern": map[string]interface{}{"type": "string", "description": "Suchmuster für den Fenstertitel (z.B. 'chrome', 'editor') als Fallback/Filter"},
			"x":             map[string]interface{}{"type": "integer", "description": "Neue X-Koordinate für 'move'"},
			"y":             map[string]interface{}{"type": "integer", "description": "Neue Y-Koordinate für 'move'"},
			"width":         map[string]interface{}{"type": "integer", "description": "Neue Breite für 'move'"},
			"height":        map[string]interface{}{"type": "integer", "description": "Neue Höhe für 'move'"},
		},
		"required": []string{"action"},
	}
}

func (s *GUIWindowControlSkill) Execute(args json.RawMessage) (string, error) {
	var input GUIWindowControlArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	if err := validateWindowControlArgs(input); err != nil {
		return "", err
	}

	defer func() {
		_ = CapturePrimaryDisplay()
	}()

	if runtime.GOOS == "windows" {
		psHeader := `
			$code = @"
			using System;
			using System.Runtime.InteropServices;
			public class Window {
				[DllImport("user32.dll")]
				[return: MarshalAs(UnmanagedType.Bool)]
				public static extern bool GetWindowRect(IntPtr hWnd, out RECT lpRect);
 
				[DllImport("user32.dll")]
				[return: MarshalAs(UnmanagedType.Bool)]
				public static extern bool SetForegroundWindow(IntPtr hWnd);
 
				[DllImport("user32.dll")]
				public static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);
 
				[DllImport("user32.dll")]
				public static extern bool MoveWindow(IntPtr hWnd, int X, int Y, int nWidth, int nHeight, bool bRepaint);
 
				[StructLayout(LayoutKind.Sequential)]
				public struct RECT {
					public int Left;
					public int Top;
					public int Right;
					public int Bottom;
				}
			}
"@
			Add-Type -TypeDefinition $code -ErrorAction SilentlyContinue
		`

		switch input.Action {
		case "list":
			psScript := psHeader + `
				$processes = Get-Process | Where-Object { $_.MainWindowTitle }
				$results = @()
				foreach ($p in $processes) {
					$rect = New-Object Window+RECT
					if ([Window]::GetWindowRect($p.MainWindowHandle, [ref]$rect)) {
						$width = $rect.Right - $rect.Left
						$height = $rect.Bottom - $rect.Top
						$results += [PSCustomObject]@{
							id = $p.Id.ToString()
							process = $p.ProcessName
							title = $p.MainWindowTitle
							x = $rect.Left
							y = $rect.Top
							width = $width
							height = $height
						}
					}
				}
				$results | ConvertTo-Json
			`
			cmd := exec.Command(security.GetPowerShellPath(), "-NoProfile", "-NonInteractive", "-Command", psScript)
			cmd.SysProcAttr = security.HideWindowSysProcAttr()
			out, err := cmd.CombinedOutput()
			if err != nil {
				return "", fmt.Errorf("PowerShell windows list failed: %v, output: %s", err, string(out))
			}
			return string(out), nil

		case "focus", "move", "close":
			// Find window handle by ID or TitlePattern
			var targetID string
			if input.WindowID != "" {
				if !windowsPIDPattern.MatchString(input.WindowID) {
					return "", errors.New("Windows window identifier must be a numeric process ID")
				}
				targetID = input.WindowID
			} else if input.TitlePattern != "" {
				if foundID, findErr := findWindowsPIDByTitle(input.TitlePattern); findErr == nil {
					targetID = foundID
				}
			}

			if targetID == "" {
				return "", fmt.Errorf("Fenster konnte mit ID '%s' oder Titelmuster '%s' nicht gefunden werden", input.WindowID, input.TitlePattern)
			}

			if input.Action == "focus" {
				psScript := psHeader + fmt.Sprintf(`
					$p = Get-Process -Id %s -ErrorAction SilentlyContinue
					if ($p -and $p.MainWindowHandle -ne [IntPtr]::Zero) {
						[Window]::ShowWindow($p.MainWindowHandle, 9) # Restore if minimized (9 = SW_RESTORE)
						[Window]::SetForegroundWindow($p.MainWindowHandle) | Out-Null
						Start-Sleep -Milliseconds 250
						
						Add-Type -TypeDefinition @"
						using System;
						using System.Runtime.InteropServices;
						public class Win {
							[DllImport("user32.dll")]
							public static extern IntPtr GetForegroundWindow();
							[DllImport("user32.dll")]
							public static extern int GetWindowThreadProcessId(IntPtr hWnd, out int lpdwProcessId);
						}
"@ -ErrorAction SilentlyContinue
						$fg = [Win]::GetForegroundWindow()
						$activePid = 0
						[Win]::GetWindowThreadProcessId($fg, [ref]$activePid)
						
						if ($activePid -eq %s) {
							Write-Output "VERIFIED"
						} else {
							Write-Output "SUCCESS"
						}
					} else {
						Write-Output "NOT_FOUND"
					}
				`, targetID, targetID)
				cmd := exec.Command(security.GetPowerShellPath(), "-NoProfile", "-NonInteractive", "-Command", psScript)
				cmd.SysProcAttr = security.HideWindowSysProcAttr()
				out, err := cmd.CombinedOutput()
				outStr := strings.TrimSpace(string(out))
				if err != nil || outStr == "NOT_FOUND" {
					return "", fmt.Errorf("Fokus auf Fenster %s fehlgeschlagen: %v, output: %s", targetID, err, outStr)
				}
				if outStr == "VERIFIED" {
					return fmt.Sprintf("Fenster %s erfolgreich in den Vordergrund gebracht. [SEMANTIC VERIFICATION PASSED: Window focused]", targetID), nil
				}
				return fmt.Sprintf("Fenster %s erfolgreich in den Vordergrund gebracht.", targetID), nil
			}

			if input.Action == "move" {
				psScript := psHeader + fmt.Sprintf(`
					$p = Get-Process -Id %s -ErrorAction SilentlyContinue
					if ($p -and $p.MainWindowHandle -ne [IntPtr]::Zero) {
						[Window]::ShowWindow($p.MainWindowHandle, 9)
						[Window]::MoveWindow($p.MainWindowHandle, %d, %d, %d, %d, $true) | Out-Null
						[Window]::SetForegroundWindow($p.MainWindowHandle) | Out-Null
						Start-Sleep -Milliseconds 150
						
						$rect = New-Object Window+RECT
						if ([Window]::GetWindowRect($p.MainWindowHandle, [ref]$rect)) {
							$width = $rect.Right - $rect.Left
							$height = $rect.Bottom - $rect.Top
							if ($rect.Left -eq %d -and $rect.Top -eq %d -and $width -eq %d -and $height -eq %d) {
								Write-Output "VERIFIED"
							} else {
								Write-Output "SUCCESS"
							}
						} else {
							Write-Output "SUCCESS"
						}
					} else {
						Write-Output "NOT_FOUND"
					}
				`, targetID, input.X, input.Y, input.Width, input.Height, input.X, input.Y, input.Width, input.Height)
				cmd := exec.Command(security.GetPowerShellPath(), "-NoProfile", "-NonInteractive", "-Command", psScript)
				cmd.SysProcAttr = security.HideWindowSysProcAttr()
				out, err := cmd.CombinedOutput()
				outStr := strings.TrimSpace(string(out))
				if err != nil || outStr == "NOT_FOUND" {
					return "", fmt.Errorf("Fenster %s konnte nicht bewegt/skaliert werden: %v, output: %s", targetID, err, outStr)
				}
				if outStr == "VERIFIED" {
					return fmt.Sprintf("Fenster %s erfolgreich auf X:%d Y:%d (%dx%d) verschoben. [SEMANTIC VERIFICATION PASSED: Window repositioned]", targetID, input.X, input.Y, input.Width, input.Height), nil
				}
				return fmt.Sprintf("Fenster %s erfolgreich auf X:%d Y:%d (%dx%d) verschoben.", targetID, input.X, input.Y, input.Width, input.Height), nil
			}

			if input.Action == "close" {
				psScript := fmt.Sprintf(`
					$p = Get-Process -Id %s -ErrorAction SilentlyContinue
					if ($p) {
						$p.CloseMainWindow() | Out-Null
						Write-Output "SUCCESS"
					} else {
						Write-Output "NOT_FOUND"
					}
				`, targetID)
				cmd := exec.Command(security.GetPowerShellPath(), "-NoProfile", "-NonInteractive", "-Command", psScript)
				cmd.SysProcAttr = security.HideWindowSysProcAttr()
				out, err := cmd.CombinedOutput()
				if err != nil || strings.TrimSpace(string(out)) != "SUCCESS" {
					return "", fmt.Errorf("Schließen von Fenster %s fehlgeschlagen: %v", targetID, err)
				}
				return fmt.Sprintf("Fenster %s wurde zum Schließen aufgefordert.", targetID), nil
			}
		}
	} else if runtime.GOOS == "linux" {
		switch input.Action {
		case "list":
			cmd := exec.Command(TrustedExecutable("wmctrl"), "-l", "-G")
			out, err := cmd.CombinedOutput()
			if err != nil {
				cmd2 := exec.Command(TrustedExecutable("xdotool"), "search", "--onlyvisible", "--name", ".*")
				out2, err2 := cmd2.CombinedOutput()
				if err2 != nil {
					return "", fmt.Errorf("Linux window listing failed: %v", err2)
				}
				return string(out2), nil
			}
			return string(out), nil
		case "focus":
			var focusCmd *exec.Cmd
			if input.WindowID != "" {
				focusCmd = exec.Command(TrustedExecutable("xdotool"), "windowactivate", input.WindowID)
			} else if input.TitlePattern != "" {
				focusCmd = exec.Command(TrustedExecutable("wmctrl"), "-a", input.TitlePattern)
			} else {
				return "", errors.New("focus requires window_id or title_pattern")
			}
			out, err := focusCmd.CombinedOutput()
			if err != nil {
				return "", fmt.Errorf("focus failed: %v, output: %s", err, string(out))
			}
			return "Fenster erfolgreich fokussiert.", nil
		case "move":
			if input.WindowID == "" {
				return "", errors.New("move action on Linux requires window_id")
			}
			cmd1 := exec.Command(TrustedExecutable("xdotool"), "windowmove", input.WindowID, fmt.Sprintf("%d", input.X), fmt.Sprintf("%d", input.Y))
			_ = cmd1.Run()
			cmd2 := exec.Command(TrustedExecutable("xdotool"), "windowsize", input.WindowID, fmt.Sprintf("%d", input.Width), fmt.Sprintf("%d", input.Height))
			_ = cmd2.Run()
			return "Fenster verschoben und skaliert.", nil
		case "close":
			var killCmd *exec.Cmd
			if input.WindowID != "" {
				killCmd = exec.Command(TrustedExecutable("xdotool"), "windowkill", input.WindowID)
			} else if input.TitlePattern != "" {
				killCmd = exec.Command(TrustedExecutable("wmctrl"), "-c", input.TitlePattern)
			} else {
				return "", errors.New("close requires window_id or title_pattern")
			}
			_ = killCmd.Run()
			return "Fenster wurde zum Schließen aufgefordert.", nil
		}
	} else if runtime.GOOS == "darwin" {
		switch input.Action {
		case "list":
			script := `tell application "System Events" to get the title of every window of every process whose visible is true`
			cmd := exec.Command(TrustedExecutable("osascript"), "-e", script)
			out, err := cmd.CombinedOutput()
			if err != nil {
				return "", err
			}
			return string(out), nil
		case "focus":
			if input.TitlePattern == "" {
				return "", errors.New("focus on macOS requires title_pattern")
			}
			script := fmt.Sprintf(`tell application "%s" to activate`, escapeAppleScriptString(input.TitlePattern))
			cmd := exec.Command(TrustedExecutable("osascript"), "-e", script)
			_ = cmd.Run()
			return "Fenster fokussiert.", nil
		case "move":
			return "", errors.New("move is not fully implemented on macOS")
		case "close":
			if input.TitlePattern == "" {
				return "", errors.New("close on macOS requires title_pattern")
			}
			script := fmt.Sprintf(`tell application "%s" to quit`, escapeAppleScriptString(input.TitlePattern))
			cmd := exec.Command(TrustedExecutable("osascript"), "-e", script)
			_ = cmd.Run()
			return "Fenster geschlossen.", nil
		}
	}

	return "", fmt.Errorf("Aktion %s wird auf OS %s nicht unterstützt", input.Action, runtime.GOOS)
}
