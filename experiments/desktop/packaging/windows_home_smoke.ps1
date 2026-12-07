# Exercise the extracted app through Windows UI Automation, never via app hooks.
# This script operates only on its launched process and a disposable fixture.
param(
    [Parameter(Mandatory = $true)][string]$Executable,
    [Parameter(Mandatory = $true)][string]$Cli,
    [Parameter(Mandatory = $true)][string]$WorkDir,
    [Parameter(Mandatory = $true)][string]$Evidence
)
$ErrorActionPreference = 'Stop'
$utf8 = [System.Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = $utf8
$OutputEncoding = $utf8

Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
Add-Type -AssemblyName WindowsBase

$Executable = (Resolve-Path -LiteralPath $Executable).ProviderPath
$Cli = (Resolve-Path -LiteralPath $Cli).ProviderPath
$WorkDir = (Resolve-Path -LiteralPath $WorkDir).ProviderPath
$Evidence = (Resolve-Path -LiteralPath $Evidence).ProviderPath
$script:app = $null
$script:window = $null
$windowName = 'Personal Agent - Home'
$childScope = [System.Windows.Automation.TreeScope]::Descendants
$uia = [System.Windows.Automation.AutomationElement]
$invoke = [System.Windows.Automation.InvokePattern]
$value = [System.Windows.Automation.ValuePattern]
$buttonType = [System.Windows.Automation.ControlType]::Button
$editType = [System.Windows.Automation.ControlType]::Edit
$fixtureText = 'Native Windows fixture ' + [char]0x4ed3 + [char]0x9889 + [char]0x3002
$mockReply = '[mock ' + [char]0x00b7 + ' local only] This is a fixed fixture reply. No model or tool was called.'

function Find-WithinWindow([string]$name) {
    $condition = [System.Windows.Automation.PropertyCondition]::new($uia::NameProperty, $name)
    $script:window.FindAll($childScope, $condition)
}

function Wait-Element([string]$name, $controlType = $null, $pattern = $null, [switch]$RequireVisible, [double]$TimeoutSeconds = 12, [switch]$IfPresent) {
    $limit = [System.Diagnostics.Stopwatch]::StartNew()
    do {
        if ($script:app.HasExited) { throw "App exited waiting for '$name'." }
        try {
            $matched = @(
                Find-WithinWindow $name | Where-Object {
                    $current = $_.Current
                    $current.ProcessId -eq $script:app.Id -and
                    ($null -eq $controlType -or $current.ControlType -eq $controlType) -and
                    (-not $RequireVisible -or -not $current.IsOffscreen) -and
                    ($null -eq $pattern -or $current.IsEnabled)
                }
            )
            if ($matched.Count -gt 1) { throw "Ambiguous native controls named '$name'." }
            if ($matched.Count -eq 1) {
                if ($null -eq $pattern) { return $matched[0] }
                $handle = $null
                if ($matched[0].TryGetCurrentPattern($pattern, [ref]$handle)) { return $handle }
            }
        } catch [System.Windows.Automation.ElementNotAvailableException] {
            # MyGo replaces elements between frames; only re-resolve the read.
        }
        Start-Sleep -Milliseconds 100
    } while ($limit.Elapsed.TotalSeconds -lt $TimeoutSeconds)
    if (-not $IfPresent) { throw "Windows UIA did not expose '$name' with the expected type/pattern." }
}

function Invoke-Control([string]$name) {
    # Invoke once. On any uncertain side effect, stop rather than invoking again.
    (Wait-Element $name $buttonType ($invoke::Pattern)).Invoke()
    Write-Host "Invoked native control: $name"
}

function Select-SavedSession([string]$id, [int]$expectedRevision) {
    # The list can repaint between resolving and invoking a virtual row,
    # either returning stale or dropping the delayed read selection. Wait
    # for the idle list control, and verify the actual transition rather
    # than treating a successful Invoke return as proof of a read.
    # No initialize/create/commit or other write goes through this helper.
    $name = "Open Local $id"
    $revision = "Saved turns through revision $expectedRevision"
    $stats = [ordered]@{ attempts = 0; stale = 0; accepted_without_transition = 0 }
    for ($attempt = 1; $attempt -le 4; $attempt++) {
        $null = Wait-Element 'Refresh sessions' $buttonType ($invoke::Pattern)
        if ($null -ne (Wait-Element $revision -TimeoutSeconds 0.1 -IfPresent)) { return [pscustomobject]$stats }
        $stats['attempts']++
        $accepted = $false
        try {
            Invoke-Control $name
            $accepted = $true
        } catch {
            if ($_.Exception.GetBaseException() -isnot [System.Windows.Automation.ElementNotAvailableException]) { throw }
            $stats['stale']++
        }
        if ($null -ne (Wait-Element $revision -TimeoutSeconds 1.5 -IfPresent)) { return [pscustomobject]$stats }
        if ($accepted) { $stats['accepted_without_transition']++ }
        Write-Host "Waiting for saved history after read-only UIA Invoke (attempt $attempt, accepted=$accepted)."
    }
    $null = Wait-Element $revision
    return [pscustomobject]$stats
}

function Set-Edit([string]$name, [string]$text) {
    $field = Wait-Element $name $editType ($value::Pattern)
    if ($field.Current.IsReadOnly) { throw "Native edit '$name' is read-only." }
    $field.SetValue($text)
    $limit = [System.Diagnostics.Stopwatch]::StartNew()
    do {
        $field = Wait-Element $name $editType ($value::Pattern)
        if ($field.Current.Value -ceq $text) { return }
        Start-Sleep -Milliseconds 100
    } while ($limit.Elapsed.TotalSeconds -lt 10)
    throw "Native edit '$name' did not expose the exact assigned value."
}

function Dump-Tree {
    if ($null -eq $script:window) { return }
    try {
        $rows = @($script:window.FindAll(
            $childScope, [System.Windows.Automation.Condition]::TrueCondition
        ) | Select-Object -First 100 | ForEach-Object {
            $current = $_.Current
            if ($current.ProcessId -eq $script:app.Id) {
                "{0} enabled={1} offscreen={2}: {3}" -f $current.ControlType.ProgrammaticName, $current.IsEnabled, $current.IsOffscreen, $current.Name
            }
        })
        $rows | Set-Content -LiteralPath (Join-Path $Evidence 'windows-home-uia.txt') -Encoding UTF8
        foreach ($row in $rows) { Write-Host "Fixture UIA: $row" }
    } catch {
        Write-Host "Unable to dump this fixture's UIA tree: $($_.Exception.GetType().Name)"
    }
}

function Start-Home([string]$phase) {
    $script:window = $null
    $script:app = Start-Process -FilePath $Executable -WorkingDirectory $WorkDir -PassThru `
        -RedirectStandardOutput (Join-Path $Evidence "windows-home-$phase.out") `
        -RedirectStandardError (Join-Path $Evidence "windows-home-$phase.err")
    # Windows PowerShell's redirected Start-Process can otherwise lose
    # ExitCode after shutdown. Keep the exact process handle until Dispose.
    $null = $script:app.Handle
    $limit = [System.Diagnostics.Stopwatch]::StartNew()
    do {
        if ($script:app.HasExited) { throw "Extracted app exited before its no-argument window." }
        $script:app.Refresh()
        $hwnd = $script:app.MainWindowHandle
        if ($hwnd -ne [IntPtr]::Zero -and $script:app.MainWindowTitle -ceq $windowName) {
            $root = $uia::FromHandle($hwnd)
            if ($root.Current.ProcessId -eq $script:app.Id) {
                $script:window = $root
                break
            }
        }
        Start-Sleep -Milliseconds 100
    } while ($limit.Elapsed.TotalSeconds -lt 12)
    if ($null -eq $script:window) {
        throw "Hosted desktop did not expose the extracted process's no-argument window; no interaction verified."
    }
    $null = Wait-Element 'Offline Home' -RequireVisible
}

function Stop-Home([switch]$CloseGracefully) {
    if ($null -eq $script:app) { return }
    try {
        if (-not $script:app.HasExited) {
            if ($CloseGracefully) {
                if (-not $script:app.CloseMainWindow() -or -not $script:app.WaitForExit(5000)) {
                    throw 'The extracted app did not exit after closing its main window.'
                }
                $exitCode = $script:app.get_ExitCode()
                if ($exitCode -ne 0) { throw "The extracted app closed with exit code $exitCode." }
            } else {
                $script:app.Kill()
                $null = $script:app.WaitForExit(5000)
            }
        }
    } finally {
        if (-not $script:app.HasExited) {
            $script:app.Kill()
            $null = $script:app.WaitForExit(5000)
        }
        $script:app.Dispose()
        $script:app = $null
        $script:window = $null
    }
}

function Read-State([string]$action, [string]$id = '') {
    $parameters = @('sessions', "-action=$action", "-state=$state")
    if ($id) { $parameters += "-session-id=$id" }
    $result = & $Cli @parameters
    if ($LASTEXITCODE -ne 0) { throw "Extracted CLI rejected read-only session $action." }
    ($result -join [Environment]::NewLine) | ConvertFrom-Json
}

function Assert-EmptyState {
    if (Get-ChildItem -LiteralPath $state -Force | Select-Object -First 1) {
        throw 'The app initialized state before explicit permission.'
    }
}

function Assert-Unsaved([string]$id) {
    $page = Read-State 'read' $id
    if ($page.session.id -cne $id -or $page.session.revision -ne 0 -or @($page.turns).Count -ne 0) {
        throw 'A turn persisted before the explicit mock save action.'
    }
}

function Assert-Saved([string]$id) {
    $page = Read-State 'read' $id
    if ($page.session.id -cne $id -or $page.session.revision -ne 1 -or @($page.turns).Count -ne 1 -or
        $page.turns[0].revision -ne 1 -or $page.turns[0].user_text -cne $fixtureText -or
        -not $page.turns[0].operation_id -or $page.turns[0].assistant_text -cne $mockReply) {
        throw 'Read-only CLI did not find exactly one committed synthetic turn.'
    }
}

$session = [System.Diagnostics.Process]::GetCurrentProcess().SessionId
Write-Host "Runner session: $session UserInteractive=$([Environment]::UserInteractive)"
if ($session -eq 0) {
    throw 'Hosted step is in service Session 0; cannot verify interactive desktop controls.'
}
$state = Join-Path $WorkDir ("private session state " + [Guid]::NewGuid().ToString('N'))
$null = New-Item -ItemType Directory -Path $state
try {
    # On Windows, a mode bit is not an ACL. Restrict this disposable folder
    # to the current runner SID; both the test app and read-only CLI use it.
    $identity = [System.Security.Principal.WindowsIdentity]::GetCurrent()
    try {
        $owner = $identity.User
        $acl = [System.Security.AccessControl.DirectorySecurity]::new()
        $acl.SetOwner($owner)
        $acl.SetAccessRuleProtection($true, $false)
        $rule = [System.Security.AccessControl.FileSystemAccessRule]::new(
            $owner, 'FullControl', 'ContainerInherit, ObjectInherit', 'None', 'Allow'
        )
        $acl.AddAccessRule($rule)
        Set-Acl -LiteralPath $state -AclObject $acl
        $actual = Get-Acl -LiteralPath $state
        $entries = @($actual.GetAccessRules($true, $true, [System.Security.Principal.SecurityIdentifier]))
        if (-not $actual.AreAccessRulesProtected -or $entries.Count -ne 1 -or $entries[0].IdentityReference -ne $owner) {
            throw 'The disposable state directory does not have its expected private ACL.'
        }
    } finally {
        $identity.Dispose()
    }

    Start-Home 'initial'
    Assert-EmptyState
    Invoke-Control 'Sessions'
    $null = Wait-Element 'Home / Sessions'
    Set-Edit 'Private local session directory' $state
    Assert-EmptyState
    Invoke-Control 'Initialize empty private directory'
    $null = Wait-Element 'Private local sessions opened.'
    if (@((Read-State 'list').sessions).Count -ne 0) { throw 'Newly initialized state already contains a session.' }
    Invoke-Control 'Create local session'
    $null = Wait-Element 'Created a local session.'
    $sessions = @((Read-State 'list').sessions)
    if ($sessions.Count -ne 1 -or -not $sessions[0].id) { throw 'The native create must create exactly one session.' }
    $id = $sessions[0].id
    $initialRead = Select-SavedSession $id 0
    Assert-Unsaved $id
    Set-Edit 'Local message for mock turn' $fixtureText
    $null = Wait-Element 'Discard local draft'
    Assert-Unsaved $id
    Write-Host 'Exact draft is present in Windows UIA, but SQLite revision remains 0 before explicit save.'
    Invoke-Control 'Commit mock turn'
    $null = Wait-Element 'Mock turn committed locally.'
    $null = Wait-Element 'Saved turns through revision 1'
    Assert-Saved $id
    Stop-Home -CloseGracefully

    Start-Home 'reopen'
    Invoke-Control 'Sessions'
    Set-Edit 'Private local session directory' $state
    Invoke-Control 'Open local sessions'
    $null = Wait-Element 'Private local sessions opened.'
    $reopenRead = Select-SavedSession $id 1
    $null = Wait-Element "You: $fixtureText"
    Assert-Saved $id
    $field = Wait-Element 'Local message for mock turn' $editType ($value::Pattern)
    if ($field.Current.Value) { throw 'A draft was restored instead of just the saved history.' }
    Stop-Home -CloseGracefully
    $proof = 'Downloaded Windows Home: native UIA initialize/create/edit, no pre-save write, explicit mock save, fresh-process reopen; exact SQLite only via read-only extracted CLI.'
    $proof | Set-Content -LiteralPath (Join-Path $Evidence 'windows-home-proof.txt') -Encoding UTF8
    Write-Host $proof
    # A passing scenario proves the transition eventually landed, not that
    # a dropped read-only Invoke was a successful first click.
    $metrics = [ordered]@{ initial_session_read = $initialRead; reopened_session_read = $reopenRead } | ConvertTo-Json -Compress
    $metrics | Set-Content -LiteralPath (Join-Path $Evidence 'windows-home-read-metrics.json') -Encoding UTF8
    Write-Host "Read-only UIA metrics: $metrics"
} catch {
    Dump-Tree
    throw
} finally {
    Stop-Home
    Remove-Item -LiteralPath $state -Recurse -Force
}
