[Setup]
AppId=AudioLink
AppName=AudioLink
AppVersion=0.1.5
AppPublisher=AudioLink
DefaultDirName={localappdata}\Programs\AudioLink
DefaultGroupName=AudioLink
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
CloseApplications=yes
RestartApplications=no
OutputDir=..\dist\windows
OutputBaseFilename=AudioLink-Setup-0.1.5-x64
UninstallDisplayIcon={app}\AudioLink.exe
Compression=lzma2
SolidCompression=yes

[Files]
Source: "..\dist\windows\AudioLink.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\windows\libopus.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\windows\NOTICE.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\windows\OPUS-LICENSE.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\windows\OPUS-PACKAGE-LICENSE.txt"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\AudioLink"; Filename: "{app}\AudioLink.exe"
