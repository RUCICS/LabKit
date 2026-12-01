# 安装 LabKit 命令行工具（Windows PowerShell 5.1 及以上）：
#
#   irm __LABKIT_BASE_URL__/api/cli/install.ps1 | iex
#
# 从 LabKit 服务器下载适合本机的 labkit.exe，按发布时的 SHA-256 校验，装到
# %USERPROFILE%\.labkit\bin，并加入当前用户的 PATH（新开的 PowerShell 和
# cmd 窗口都能用，当前窗口立即可用）。可以重复运行：会换成服务器上的当前
# 版本，不会重复添加 PATH。
#
# 环境变量：
#   LABKIT_INSTALL_DIR        安装目录，默认 %USERPROFILE%\.labkit\bin
#   LABKIT_VERSION            安装指定版本，默认为服务器上的最新版本
#   LABKIT_NO_MODIFY_PATH=1   不修改 PATH

& {
    $ErrorActionPreference = 'Stop'
    # PowerShell 5.1 的下载进度条会让 Invoke-WebRequest 慢几十倍。
    $ProgressPreference = 'SilentlyContinue'
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $BaseUrl = if ($env:LABKIT_BASE_URL) { $env:LABKIT_BASE_URL } else { '__LABKIT_BASE_URL__' }
    $InstallDir = if ($env:LABKIT_INSTALL_DIR) { $env:LABKIT_INSTALL_DIR } else { Join-Path $HOME '.labkit\bin' }

    function Fail([string]$Message) { throw "labkit 安装失败：$Message" }

    # --- 平台 ---------------------------------------------------------------
    $arch = $null
    try { $arch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString() } catch { }
    if (-not $arch) {
        $arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    }
    switch -Regex ($arch) {
        '^(X64|AMD64)$' { $arch = 'amd64'; break }
        '^ARM64$' { $arch = 'arm64'; break }
        default { Fail "不支持的处理器架构：$arch" }
    }

    # --- 下载与校验 ---------------------------------------------------------
    $tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("labkit-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        if ($env:LABKIT_VERSION) {
            $version = $env:LABKIT_VERSION
        } else {
            $version = ([string](Invoke-RestMethod -UseBasicParsing "$BaseUrl/api/cli/latest")).Trim()
        }
        if (-not $version) { Fail '服务器没有提供可安装的版本' }

        $asset = "labkit_${version}_windows_$arch.zip"
        $zip = Join-Path $tmp $asset
        $sums = Join-Path $tmp 'checksums.txt'
        Write-Host "正在下载 labkit ${version}（windows/${arch}）……"
        Invoke-WebRequest -UseBasicParsing "$BaseUrl/api/cli/dist/$version/$asset" -OutFile $zip
        Invoke-WebRequest -UseBasicParsing "$BaseUrl/api/cli/dist/$version/checksums.txt" -OutFile $sums

        $want = $null
        foreach ($line in [System.IO.File]::ReadAllLines($sums)) {
            $parts = $line.Trim() -split '\s+'
            if ($parts.Count -ge 2 -and $parts[1] -eq $asset) { $want = $parts[0].ToLowerInvariant() }
        }
        if (-not $want) { Fail "checksums.txt 中没有 $asset" }
        $got = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash.ToLowerInvariant()
        if ($got -ne $want) { Fail "$asset 的校验和不匹配（应为 ${want}，实际为 ${got}）" }

        $unpacked = Join-Path $tmp 'unpacked'
        Expand-Archive -Path $zip -DestinationPath $unpacked -Force
        $exe = Join-Path $unpacked "labkit-windows-$arch.exe"
        if (-not (Test-Path -LiteralPath $exe)) { Fail "安装包中没有 labkit-windows-$arch.exe" }
        New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
        $target = Join-Path $InstallDir 'labkit.exe'
        try {
            Copy-Item -LiteralPath $exe -Destination $target -Force
        } catch {
            Fail "无法写入 ${target}。如果 labkit 正在运行，请先关闭它再重试。"
        }
        Write-Host "已安装：$target"
    } finally {
        Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
    }

    # --- PATH ---------------------------------------------------------------
    $norm = { param($p) $p.Trim().TrimEnd('\') }
    $wantDir = & $norm $InstallDir
    if ($env:LABKIT_NO_MODIFY_PATH -ne '1') {
        # 直接读写注册表，保留 %USERPROFILE% 这类未展开的条目和 REG_EXPAND_SZ 类型。
        $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
        try {
            $current = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            $entries = @($current -split ';' | Where-Object { $_.Trim() })
            $present = $entries | Where-Object { (& $norm ([Environment]::ExpandEnvironmentVariables($_))) -ieq $wantDir }
            if (-not $present) {
                $key.SetValue('Path', ((@($InstallDir) + $entries) -join ';'), [Microsoft.Win32.RegistryValueKind]::ExpandString)
                # 设置并删除一个临时变量，借此通知资源管理器等程序环境变量已更新，新开的窗口才会看到新的 PATH。
                [Environment]::SetEnvironmentVariable('LABKIT_INSTALLER_REFRESH', '1', 'User')
                [Environment]::SetEnvironmentVariable('LABKIT_INSTALLER_REFRESH', $null, 'User')
                Write-Host "已把 $InstallDir 加入用户 PATH。"
            }
        } finally {
            $key.Close()
        }
    }
    $sessionHas = $env:Path -split ';' | Where-Object { $_ -and ((& $norm $_) -ieq $wantDir) }
    if (-not $sessionHas) { $env:Path = "$InstallDir;$env:Path" }

    Write-Host ''
    Write-Host '当前窗口已经可以使用 labkit；新开的 PowerShell 或 cmd 窗口也可以。'
    Write-Host '下一步：在实验材料包的文件夹里运行 labkit auth，绑定你的账号（只需一次）。'
    Write-Host "在材料包以外的目录绑定时，请写上服务器地址：labkit --server-url $BaseUrl auth"
}
