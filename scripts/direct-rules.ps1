# Print examples and inspect generated configuration locally. Never writes files.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ipaddress]$Phone,
    [Parameter(Mandatory)][ipaddress]$Stun,
    [ValidateRange(1,65535)][int]$Port = 3478,
    [string]$ConfigPre,
    [string]$XrayConfig
)
$ErrorActionPreference = 'Stop'
foreach ($address in @($Phone,$Stun)) {
    if ($address.AddressFamily -ne 'InterNetwork' -or [IPAddress]::IsLoopback($address) -or $address.GetAddressBytes()[0] -in 0,224,255) { throw 'Use two public IPv4 addresses.' }
}
if ($Phone.Equals($Stun)) { throw 'Phone and STUN addresses must differ.' }
$phoneNet = "$Phone/32"
$stunNet = "$Stun/32"
$sing = @(
    [ordered]@{network='udp';ip_cidr=@($phoneNet);action='route';outbound='direct'}
    [ordered]@{network='udp';ip_cidr=@($stunNet);port=@($Port);action='route';outbound='direct'}
)
$xray = @(
    [ordered]@{type='field';network='udp';ip=@($phoneNet);outboundTag='direct'}
    [ordered]@{type='field';network='udp';ip=@($stunNet);port="$Port";outboundTag='direct'}
)
[ordered]@{'sing-box route.rules'=$sing;'Xray routing.rules'=$xray} | ConvertTo-Json -Depth 6
function Show-DirectRule {
    param([string]$Path,[bool]$IsTun)
    if (!$Path) { return }
    try { $json = Get-Content -Encoding UTF8 -Raw -LiteralPath $Path | ConvertFrom-Json -ErrorAction Stop }
    catch { throw 'Unable to load JSON locally.' }
    if ($IsTun) {
        $rules = $json.route.rules
        $kind = 'sing-box'
        $direct = @($json.outbounds | Where-Object { $_.type -eq 'direct' -and $_.tag -eq 'direct' })
    } else {
        $rules = $json.routing.rules
        $kind = 'Xray'
        $direct = @($json.outbounds | Where-Object { $_.protocol -eq 'freedom' -and $_.tag -eq 'direct' })
    }
    if (!$direct.Count) { Write-Warning "$kind has no recognized direct outbound." }
    foreach ($net in @($phoneNet,$stunNet)) {
        $found = @()
        $index = 0
        foreach ($rule in $rules) {
            $index++
            if ($IsTun) {
                if ($rule.outbound -ne 'direct' -or ($rule.action -and $rule.action -ne 'route')) { continue }
                $ips = @($rule.ip_cidr)
            } else {
                if ($rule.outboundTag -ne 'direct') { continue }
                $ips = @($rule.ip)
            }
            if ($ips.Count -ne 1 -or ($ips[0] -ne $net -and $ips[0] -ne $net.Split('/')[0])) { continue }
            if ((@($rule.network) -join ',') -ne 'udp') { continue }
            if ($net -eq $phoneNet -and ($rule.port -or $rule.port_range)) { continue }
            if ($net -eq $stunNet -and (@($rule.port) -join ',') -ne "$Port") { continue }
            $found += $index
        }
        if (!$found.Count) { Write-Warning "$kind - no explicit UDP direct rule detected for $net" }
        else { Write-Output "$kind - matching fields for $net at rule $($found -join ', ')" }
    }
    Write-Output 'Static fields only. Check earlier rules, additional conditions, effective outbound and traffic logs.'
}
Show-DirectRule $ConfigPre $true
Show-DirectRule $XrayConfig $false
