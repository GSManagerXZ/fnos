[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[0-9]+\.[0-9]+\.[0-9]+$')][string]$Version,
    [ValidatePattern('\A[a-z0-9][a-z0-9.:-]*/[a-z0-9._/-]+:latest\z')][string]$ImageReference = 'docker.io/xiaozhu674/gameservermanager:latest',
    [Parameter(Mandatory)][string]$Setup,
    [Parameter(Mandatory)][ValidatePattern('^[a-fA-F0-9]{64}$')][string]$SetupSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[^\r\n]+$')][string]$ChangeLog
)

$ErrorActionPreference = 'Stop'
$setupPath = (Resolve-Path -LiteralPath $Setup).ProviderPath
if ((Get-FileHash -Algorithm SHA256 -LiteralPath $setupPath).Hash -ne $SetupSHA256) { throw '网关程序与指定摘要不符，未打包。' }
$header = [byte[]]::new(64)
$stream = [IO.File]::OpenRead($setupPath)
try {
    if ($stream.Read($header, 0, $header.Length) -ne $header.Length -or
        [BitConverter]::ToUInt32($header, 0) -ne 0x464c457f -or
        $header[4] -ne 2 -or $header[5] -ne 1 -or [BitConverter]::ToUInt16($header, 18) -ne 62) {
        throw '网关程序不是 Linux AMD64 ELF，未打包。'
    }
} finally { $stream.Dispose() }

$stage = Join-Path $PSScriptRoot ('build\stage-' + $Version + '-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $stage | Out-Null
Copy-Item -Path (Join-Path $PSScriptRoot 'package\*') -Destination $stage -Recurse
$manifest = Join-Path $stage 'manifest'
$text = [IO.File]::ReadAllText($manifest).Replace('@PACKAGE_VERSION@', $Version).Replace('@CHANGELOG@', $ChangeLog)
[IO.File]::WriteAllText($manifest, $text.Replace("`r`n", "`n"))
$compose = Join-Path $stage 'app\docker\docker-compose.yaml'
$text = [IO.File]::ReadAllText($compose).Replace('@IMAGE_REFERENCE@', $ImageReference)
[IO.File]::WriteAllText($compose, $text.Replace("`r`n", "`n"))
$payload = Join-Path $stage 'app\fnos'
New-Item -ItemType Directory -Path $payload | Out-Null
Copy-Item -LiteralPath $setupPath -Destination (Join-Path $payload 'gsm-fnos-setup')
$digest = $SetupSHA256.ToLowerInvariant()
[IO.File]::WriteAllText((Join-Path $payload 'setup.sha256'), "$digest  gsm-fnos-setup`n")
[IO.File]::WriteAllText((Join-Path $payload 'SOURCE.txt'), "Image: $ImageReference`nImage source: https://github.com/GSManagerXZ/GameServerManager`nThe actual image source revision is recorded in its org.opencontainers.image.revision label.`nThe image contains the Panel and Agent notices under /usr/share/doc/gsmanager4/.`nfnOS setup SHA-256: $digest`n")
foreach ($component in 'GSM-panel', 'GSM-agent') {
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot "..\$component\LICENSE") -Destination (Join-Path $payload "LICENSE-$component.txt")
}
Get-Item -LiteralPath $stage
