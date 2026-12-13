# Install the MailX CLI on Windows.
#
#   irm https://<your MailX site>/install.ps1 | iex
#
# Downloads mailx.exe from the latest GitHub release, checks it against the
# release's checksums, puts it in %LOCALAPPDATA%\Programs\mailx and adds that
# folder to your PATH. Pin a version with $env:MAILX_VERSION = "v0.50.0".
# Run it again any time to update.
$ErrorActionPreference = "Stop"

$Repo = "Ferousco-dev/Mailx"
$Version = if ($env:MAILX_VERSION) { $env:MAILX_VERSION } else { "latest" }
$Dir = if ($env:MAILX_INSTALL_DIR) { $env:MAILX_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "Programs\mailx" }

$Arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }
$File = "mailx_windows_$Arch.exe"
$Base = if ($Version -eq "latest") { "https://github.com/$Repo/releases/latest/download" } else { "https://github.com/$Repo/releases/download/$Version" }

[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$Tmp = Join-Path ([IO.Path]::GetTempPath()) ("mailx-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $Tmp | Out-Null
try {
  Write-Host "Downloading mailx for windows/$Arch..."
  Invoke-WebRequest -UseBasicParsing -Uri "$Base/$File" -OutFile (Join-Path $Tmp $File)
  Invoke-WebRequest -UseBasicParsing -Uri "$Base/checksums.txt" -OutFile (Join-Path $Tmp "checksums.txt")

  $Want = (Get-Content (Join-Path $Tmp "checksums.txt") | Where-Object { ($_ -split "\s+")[1] -in @($File, "*$File") } | ForEach-Object { ($_ -split "\s+")[0] }) | Select-Object -First 1
  if (-not $Want) { throw "No checksum listed for $File." }
  $Got = (Get-FileHash -Algorithm SHA256 (Join-Path $Tmp $File)).Hash.ToLower()
  if ($Got -ne $Want.ToLower()) { throw "The download doesn't match its checksum, so it was not installed." }

  New-Item -ItemType Directory -Force -Path $Dir | Out-Null
  Move-Item -Force (Join-Path $Tmp $File) (Join-Path $Dir "mailx.exe")
} finally {
  Remove-Item -Recurse -Force $Tmp -ErrorAction SilentlyContinue
}

$UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (-not (($UserPath -split ";") -contains $Dir)) {
  [Environment]::SetEnvironmentVariable("Path", "$UserPath;$Dir", "User")
  Write-Host "Added $Dir to your PATH. Open a new terminal to use it."
}
& (Join-Path $Dir "mailx.exe") version
Write-Host "Next: run  mailx login"
