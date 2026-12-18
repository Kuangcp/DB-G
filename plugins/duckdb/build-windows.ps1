<#
.SYNOPSIS
  Build a Windows DuckDB plugin package for DB-G.

.DESCRIPTION
  Builds plugins/duckdb as bin\db-g-plugin-duckdb.exe, optionally copies
  libduckdb.dll as lib\duckdb.dll, and produces
  dist\plugins\duckdb-<version>-windows-amd64.dbgp for "Settings -> Plugins ->
  Install from file".

.PARAMETER Version
  Plugin version written into the package name (default 1.1.1).

.PARAMETER DuckDBLib
  Optional path to duckdb.dll. If omitted, the plugin uses DUCKDB_LIBRARY_PATH
  or a system-wide DuckDB installation.
#>
param(
    [string]$Version = "1.1.1",
    [string]$DuckDBLib = ""
)

$ErrorActionPreference = "Stop"
$here = $PSScriptRoot
$root = (Resolve-Path (Join-Path $here "..\..")).Path
$outDir = Join-Path $root "dist\plugins\duckdb\$Version"
$binDir = Join-Path $outDir "bin"
$libDir = Join-Path $outDir "lib"
$package = Join-Path $root "dist\plugins\duckdb-$Version-windows-amd64.dbgp"

New-Item -ItemType Directory -Force -Path $binDir | Out-Null
Copy-Item -Force (Join-Path $here "manifest.json") (Join-Path $outDir "manifest.json")

$env:CGO_ENABLED = "0"
$env:GOOS = "windows"
$env:GOARCH = "amd64"
Push-Location $here
try {
    go build -trimpath -o (Join-Path $binDir "db-g-plugin-duckdb.exe") .
} finally {
    Pop-Location
}
if ($LASTEXITCODE -ne 0) { throw "go build failed" }

if ($DuckDBLib -ne "") {
    if (-not (Test-Path $DuckDBLib)) { throw "DuckDB library not found: $DuckDBLib" }
    New-Item -ItemType Directory -Force -Path $libDir | Out-Null
    Copy-Item -Force $DuckDBLib (Join-Path $libDir "duckdb.dll")
}

Push-Location $root
try {
    go run ".\tools\pluginpack" `
        -in $outDir `
        -out $package `
        -target windows/amd64
} finally {
    Pop-Location
}
if ($LASTEXITCODE -ne 0) { throw "pluginpack failed" }

Write-Host "Built: $package"
Write-Host "Install it from Settings -> Plugins -> Install from file."
