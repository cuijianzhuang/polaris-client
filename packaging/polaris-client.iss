; Inno Setup script for the Windows installer.
; Build: iscc /DAppVersion=0.1.3 polaris-client.iss
; Expects the staged files (polaris-client.exe, wintun.dll,
; README.md) next to this script under .\stage\.
#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif

[Setup]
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
Source: "stage\polaris-client.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "stage\wintun.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "stage\README.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{group}\Polaris Client Console"; Filename: "{app}\polaris-client.exe"; Parameters: "ui"; WorkingDir: "{app}"
Name: "{group}\Polaris Client (daemon)"; Filename: "{app}\polaris-client.exe"; Parameters: "daemon"; WorkingDir: "{app}"

[Run]
Filename: "{app}\polaris-client.exe"; Parameters: "version"; Description: "Show installed version"; Flags: postinstall skipifsilent nowait
