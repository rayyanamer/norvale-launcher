[CmdletBinding()]
param(
    [switch]$Msix
)

$ErrorActionPreference = 'Stop'
wails3 package GOOS=windows
if ($Msix) {
    wails3 package GOOS=windows FORMAT=msix
}
