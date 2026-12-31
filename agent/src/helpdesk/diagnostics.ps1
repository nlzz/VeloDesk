$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)

function Show-Section($Title, $Read) {
    "## $Title"
    try { $lines = @(& $Read) }
    catch {
        $lines = @(if ($_.FullyQualifiedErrorId -notlike 'NoMatchingEventsFound*') { "Não foi possível ler: $_" })
    }
    if ($lines) { $lines } else { 'nenhum' }
    ''
}

Show-Section 'Sistema' {
    $os = Get-CimInstance Win32_OperatingSystem
    $pc = Get-CimInstance Win32_ComputerSystem
    "$($os.Caption) $($os.Version) $($os.OSArchitecture)"
    "$($pc.Manufacturer) $($pc.Model), $(@(Get-CimInstance Win32_Processor)[0].Name)"
    'Memória: {0:N1} GB livres de {1:N1} GB' -f ($os.FreePhysicalMemory / 1MB), ($os.TotalVisibleMemorySize / 1MB)
    "Ligado desde $($os.LastBootUpTime.ToString('dd/MM/yyyy HH:mm')), agora são $(Get-Date -Format 'dd/MM/yyyy HH:mm')"
}
Show-Section 'Discos' {
    Get-CimInstance Win32_LogicalDisk -Filter 'DriveType=3' | ForEach-Object {
        '{0} {1:N0} GB livres de {2:N0} GB' -f $_.DeviceID, ($_.FreeSpace / 1GB), ($_.Size / 1GB)
    }
}
Show-Section 'Serviços automáticos parados' {
    Get-CimInstance Win32_Service -Filter "StartMode='Auto' AND State<>'Running'" | ForEach-Object {
        "$($_.Name) ($($_.DisplayName)): código de saída $($_.ExitCode)"
    }
}
Show-Section 'Erros das últimas 24 horas' {
    $filter = @{ LogName = 'System', 'Application'; Level = 1, 2; StartTime = (Get-Date).AddDays(-1) }
    Get-WinEvent -FilterHashtable $filter -MaxEvents 200 | Group-Object ProviderName, Id | Select-Object -First 15 | ForEach-Object {
        $last = $_.Group[0]
        $text = "$($last.Message)" -replace '\s+', ' '
        "$($last.TimeCreated.ToString('dd/MM HH:mm')) $($last.ProviderName) $($last.Id) ($($_.Count)x): $($text.Substring(0, [Math]::Min(300, $text.Length)))"
    }
}
Show-Section 'Rede' {
    Get-CimInstance Win32_NetworkAdapterConfiguration -Filter 'IPEnabled=TRUE' | ForEach-Object {
        "$($_.Description): IP $($_.IPAddress -join ', '); gateway $($_.DefaultIPGateway -join ', '); DNS $($_.DNSServerSearchOrder -join ', '); DHCP $(if ($_.DHCPEnabled) { $_.DHCPServer } else { 'desligado' })"
    }
}
