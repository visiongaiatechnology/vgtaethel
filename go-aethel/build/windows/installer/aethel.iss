; STATUS: DIAMANT VGT SUPREME
; Module: go-aethel/build/windows/installer/aethel.iss
; Purpose: Inno Setup installer for VGT AETHEL.
;
; Built by .github/workflows/windows-release.yml with
;   ISCC.exe "/DAppVersion=$env:AETHEL_VERSION" build\windows\installer\aethel.iss
; The fallback keeps a local double-click build working and is the marker
; TestReleaseIdentityIsConsistent asserts against, so the installer, wails.json and
; system/product.go cannot drift apart without a red test.
#ifndef AppVersion
  #define AppVersion "5.0.0-beta.1"
#endif

#define AppName "VGT AETHEL"
#define AppExeName "AETHEL.exe"
#define AppPublisher "VGT"
#define AppComments "AETHEL V5.0 - Sovereign Intelligence Operator OS"

; Source files live in build\bin, two levels above this script.
#define AppSourceDir "..\..\bin"

[Setup]
AppId={{6C0C63F1-4E2B-4E0A-9E4A-7B4E1E8D5C31}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher={#AppPublisher}
AppComments={#AppComments}
DefaultDirName={autopf}\VGT\{#AppName}
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
OutputDir={#AppSourceDir}\installer
OutputBaseFilename=AETHEL-{#AppVersion}-windows-x64-setup
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
UninstallDisplayIcon={app}\{#AppExeName}
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "{#AppSourceDir}\{#AppExeName}"; DestDir: "{app}"; Flags: ignoreversion
; Native runtimes must sit beside the executable. The app resolves them from its
; own directory, so a missing DLL is a start failure, not a degraded feature.
Source: "{#AppSourceDir}\onnxruntime.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#AppSourceDir}\sherpa-onnx-c-api.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#AppSourceDir}\sherpa-onnx-cxx-api.dll"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{group}\{#AppName}"; Filename: "{app}\{#AppExeName}"
Name: "{group}\{cm:UninstallProgram,{#AppName}}"; Filename: "{uninstallexe}"
Name: "{autodesktop}\{#AppName}"; Filename: "{app}\{#AppExeName}"; Tasks: desktopicon

[Run]
Filename: "{app}\{#AppExeName}"; Description: "{cm:LaunchProgram,{#StringChange(AppName, '&', '&&')}}"; Flags: nowait postinstall skipifsilent
