; Inno Setup script for the Windows installer.
; Build: iscc /DAppVersion=0.1.3 polaris-client.iss
; Expects the staged files (polaris-client.exe, polaris-app.exe,
; wintun.dll, README.md) next to this script under .\stage\.
; The desktop app (polaris-app.exe) needs the WebView2 runtime,
; which ships with Windows 11 and current Windows 10 builds.
#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif

[Setup]
SetupIconFile=stage\app.ico
AppId={{8F3B2C41-6A2E-4C0F-9D5B-1E7A3C5D9B20}
AppName=Polaris Client
AppVersion={#AppVersion}
AppPublisher=cuijianzhuang
DefaultDirName={autopf}\PolarisClient
DefaultGroupName=Polaris Client
OutputBaseFilename=polaris-client-setup-{#AppVersion}
Compression=lzma2
SolidCompression=yes
ArchitecturesInstallIn64BitMode=x64compatible
PrivilegesRequired=admin
UninstallDisplayName=Polaris Client

[Files]
Source: "stage\polaris-app.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "stage\app.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "stage\polaris-client.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "stage\wintun.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "stage\README.md"; DestDir: "{app}"; Flags: ignoreversion

[Tasks]
Name: "desktopicon"; Description: "Create a desktop shortcut"; GroupDescription: "Additional icons:"

[Icons]
Name: "{group}\Polaris Client"; Filename: "{app}\polaris-app.exe"; WorkingDir: "{app}"; IconFilename: "{app}\app.ico"
Name: "{autodesktop}\Polaris Client"; Filename: "{app}\polaris-app.exe"; WorkingDir: "{app}"; Tasks: desktopicon; IconFilename: "{app}\app.ico"
Name: "{group}\Polaris Client Console"; Filename: "{app}\polaris-client.exe"; Parameters: "ui"; WorkingDir: "{app}"
Name: "{group}\Polaris Client (daemon)"; Filename: "{app}\polaris-client.exe"; Parameters: "daemon"; WorkingDir: "{app}"

[Run]
; Register and start the daemon service during setup (admin setup):
; without it a Windows install has no data plane, like macOS before
; its LaunchDaemon. Runs before the postinstall app launch below.
Filename: "{app}\polaris-client.exe"; Parameters: "service install"; Flags: runhidden waituntilterminated
Filename: "{app}\polaris-app.exe"; Description: "Launch Polaris Client"; Flags: postinstall skipifsilent nowait
Filename: "{app}\polaris-client.exe"; Parameters: "version"; Description: "Show installed version"; Flags: postinstall skipifsilent nowait unchecked

[UninstallRun]
Filename: "{app}\polaris-client.exe"; Parameters: "service uninstall"; Flags: runhidden waituntilterminated; RunOnceId: "PolarisSvcRemove"
