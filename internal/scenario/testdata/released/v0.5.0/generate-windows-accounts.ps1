param([Parameter(Mandatory)][string]$Download)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$work = 'C:\fictional\upgrade'
if (Test-Path $work) { throw "$work must not exist" }
$archive = 'keepgoing_0.5.0_windows_amd64'
$sha = '911dbd401c44e7dbe92309d18be314f92ed6ff2d046598f6ae0a2eab666257cb'
$zip = Join-Path $Download "$archive.zip"
if ((Get-FileHash -Algorithm SHA256 $zip).Hash -ne $sha) { throw "checksum does not match the published v0.5.0 $archive.zip" }
foreach ($folder in 'bin', 'old', 'project', 'home', 'accounts\claude-example', 'accounts\grok-example') {
	New-Item -ItemType Directory -Force "$work\$folder" | Out-Null
}
Expand-Archive $zip "$work\old"
$keepgoing = (Get-ChildItem "$work\old" -Recurse -Filter keepgoing.exe).FullName
go build -o "$work\bin\claude.exe" ./internal/scenario/standin
$env:PATH = "$work\bin"
$env:USERPROFILE = $env:HOME = "$work\home"
$env:APPDATA = "$work\home\AppData\Roaming"
$env:LOCALAPPDATA = "$work\home\AppData\Local"
& $keepgoing accounts add --label 'Example studio' --provider claude-code --selection explicit_directory --account-dir "$work\accounts\claude-example" --workdir "$work\project" | Out-Null
& $keepgoing accounts add --label 'Example workshop' --provider cursor --selection explicit_directory --account-dir "$work\accounts\grok-example" | Out-Null
$out = Join-Path $PSScriptRoot 'accounts-windows'
New-Item -ItemType Directory -Force $out | Out-Null
Copy-Item "$env:APPDATA\looptender\accounts\accounts.json" $out
