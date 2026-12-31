[Setup]
AppName=OSM
AppVersion=13.0.0
DefaultDirName={autopf}\OSM
DefaultGroupName=OSM
PrivilegesRequired=lowest
OutputDir=release
OutputBaseFilename=OSM_Setup_v0.13.9
Compression=lzma2
SolidCompression=yes
WizardStyle=modern

[Languages]
Name: "russian"; MessagesFile: "compiler:Languages\Russian.isl"

[Tasks]
Name: "desktopicon"; Description: "Создать ярлык на рабочем столе"; GroupDescription: "Дополнительно:"

[Files]
Source: "dist\OSM\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{group}\OSM"; Filename: "{app}\OSM.exe"
Name: "{autodesktop}\OSM"; Filename: "{app}\OSM.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\OSM.exe"; Description: "Запустить OSM"; Flags: nowait postinstall skipifsilent
