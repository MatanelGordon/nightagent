# Tests for heavy-lock.ps1. No Pester: prints "ok <name>", "FAIL <name>: why" or
# "skip <name>: why", and exits 1 when anything failed.
#   powershell -NoProfile -ExecutionPolicy Bypass -File scripts\heavy-lock_test.ps1
# The lock folder of every test is a temp folder with a space in its name.

Set-StrictMode -Version 2
$ErrorActionPreference = 'Stop'

Get-ChildItem Env: | Where-Object { $_.Name -like 'NIGHTAGENT_LOCK_*' } | ForEach-Object { Remove-Item -LiteralPath ('Env:' + $_.Name) }

$wrapper = Join-Path $PSScriptRoot 'heavy-lock.ps1'
$shellWrapper = Join-Path $PSScriptRoot 'heavy-lock.sh'
. $wrapper

$psExe = [Diagnostics.Process]::GetCurrentProcess().MainModule.FileName
$tmp = Join-Path ([IO.Path]::GetTempPath()) ('hl test ' + [Guid]::NewGuid().ToString('N').Substring(0, 8))
$binDir = Join-Path $tmp 'bin dir'
New-Item -ItemType Directory -Path $binDir | Out-Null

$script:Failures = 0
$script:Spawned = New-Object 'Collections.Generic.List[object]'
$script:CaseNo = 0
$script:TWork = ''
$script:TLock = ''
$clock = [Diagnostics.Stopwatch]::StartNew()

function Write-TestScript([string]$Name, [string]$Body) {
    [IO.File]::WriteAllText((Join-Path $binDir $Name), $Body, (New-Object Text.ASCIIEncoding))
}

Write-TestScript 'quick.ps1' 'exit 0'
Write-TestScript 'exit7.ps1' 'exit 7'
Write-TestScript 'sleeper.ps1' @'
[IO.File]::WriteAllText($env:T_PIDFILE, [string]$PID)
Start-Sleep -Seconds ([int]$args[0])
'@
Write-TestScript 'overlap.ps1' @'
$id = $args[0]
$marker = Join-Path $env:T_WORK 'busy.marker'
try {
    $f = [IO.File]::Open($marker, 'CreateNew', 'Write', 'None')
} catch {
    [IO.File]::WriteAllText((Join-Path $env:T_WORK ('overlap-' + $id)), 'x')
    exit 3
}
Start-Sleep -Milliseconds 400
$f.Dispose()
Remove-Item -LiteralPath $marker
[IO.File]::WriteAllText((Join-Path $env:T_WORK ('done-' + $id)), 'x')
'@
Write-TestScript 'capture.ps1' @'
Copy-Item -LiteralPath (Join-Path $env:NIGHTAGENT_LOCK_DIR 'heavy.lock') -Destination (Join-Path $env:T_WORK 'captured.lock')
$lines = @(
    ('HELD=' + $env:NIGHTAGENT_LOCK_HELD), ('GOMAXPROCS=' + $env:GOMAXPROCS), ('JOBS=' + $env:JOBS),
    ('NJOBS=' + $env:NIGHTAGENT_JOBS), ('RAYON=' + $env:RAYON_NUM_THREADS), ('VITEST=' + $env:VITEST_MAX_WORKERS),
    ('LABEL=' + $env:NIGHTAGENT_LOCK_COMMAND)
)
[IO.File]::WriteAllLines((Join-Path $env:T_WORK 'env.txt'), [string[]]$lines)
'@
Write-TestScript 'marker.ps1' @'
[IO.File]::WriteAllText((Join-Path $env:T_WORK 'marker.txt'), [string]$env:NIGHTAGENT_LOCK_HELD)
'@
Write-TestScript 'say.ps1' @'
[Console]::Out.WriteLine('child says out')
[Console]::Error.WriteLine('child says err')
'@
Write-TestScript 'echo.ps1' @'
$out = @($args | ForEach-Object { '[' + $_ + ']' })
[IO.File]::WriteAllLines((Join-Path $env:T_WORK 'args.txt'), [string[]]$out)
'@

# ---------------------------------------------------------------- helpers

function Assert-That($Condition, [string]$Message) {
    if (-not $Condition) { throw $Message }
}

function Skip-Case([string]$Reason) {
    throw "SKIP:$Reason"
}

function Test-Case([string]$Name, [scriptblock]$Body) {
    $script:CaseNo++
    $script:TWork = Join-Path $tmp ("work $($script:CaseNo) dir")
    $script:TLock = Join-Path $tmp ("lock $($script:CaseNo) dir")
    try {
        New-Item -ItemType Directory -Path $script:TWork | Out-Null
        & $Body
        [Console]::Out.WriteLine("ok $Name")
    } catch {
        $m = $_.Exception.Message
        if ($m.StartsWith('SKIP:')) {
            [Console]::Out.WriteLine("skip ${Name}: " + $m.Substring(5))
        } else {
            $script:Failures++
            [Console]::Out.WriteLine("FAIL ${Name}: $m")
        }
    } finally {
        foreach ($p in $script:Spawned) {
            try { if (-not $p.HasExited) { $p.Kill() } } catch { [Console]::Error.WriteLine('cleanup: ' + $_.Exception.Message) }
        }
        $script:Spawned.Clear()
    }
}

function Wait-Until([scriptblock]$Condition, [int]$Seconds) {
    $sw = [Diagnostics.Stopwatch]::StartNew()
    while ($sw.Elapsed.TotalSeconds -lt $Seconds) {
        if (& $Condition) { return $true }
        Start-Sleep -Milliseconds 100
    }
    return $false
}

function Test-Alive([int]$ProcessId) {
    $p = Get-Process -Id $ProcessId -ErrorAction SilentlyContinue
    return ($null -ne $p -and -not $p.HasExited)
}

function Start-Proc([string]$Exe, [string[]]$ProcArgs, [string]$Cwd, [hashtable]$EnvVars) {
    $psi = New-Object Diagnostics.ProcessStartInfo
    $psi.FileName = $Exe
    $psi.Arguments = ConvertTo-CommandLine $ProcArgs
    $psi.WorkingDirectory = $Cwd
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.CreateNoWindow = $true
    $e = $psi.EnvironmentVariables
    foreach ($k in $EnvVars.Keys) {
        if ($null -eq $EnvVars[$k]) { $e.Remove($k) } else { $e[$k] = [string]$EnvVars[$k] }
    }
    $p = [Diagnostics.Process]::Start($psi)
    $script:Spawned.Add($p)
    return @{ P = $p; So = $p.StandardOutput.ReadToEndAsync(); Se = $p.StandardError.ReadToEndAsync(); Exe = $Exe }
}

function Get-BaseEnv([hashtable]$Extra) {
    $h = @{ NIGHTAGENT_LOCK_DIR = $script:TLock; NIGHTAGENT_LOCK_TEST_TIMES = '1 3 1 2 2'; T_WORK = $script:TWork }
    foreach ($k in $Extra.Keys) { $h[$k] = $Extra[$k] }
    return $h
}

function Start-Wrapper([string[]]$WrapperArgs, [hashtable]$EnvVars = @{}, [string]$Cwd = $script:TWork) {
    $all = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $wrapper) + $WrapperArgs
    return (Start-Proc $psExe $all $Cwd (Get-BaseEnv $EnvVars))
}

# Touch = a file that the test keeps fresh meanwhile, so that it never turns stale.
function Complete-Proc([hashtable]$Run, [int]$Seconds = 100, [string]$Touch = '') {
    $sw = [Diagnostics.Stopwatch]::StartNew()
    while (-not $Run.P.WaitForExit(300)) {
        if ($Touch -ne '' -and [IO.File]::Exists($Touch)) {
            try { [IO.File]::SetLastWriteTimeUtc($Touch, [DateTime]::UtcNow) } catch { [Console]::Error.WriteLine('touch: ' + $_.Exception.Message) }
        }
        if ($sw.Elapsed.TotalSeconds -gt $Seconds) {
            $Run.P.Kill()
            throw ('timed out: ' + $Run.Exe)
        }
    }
    $Run.P.WaitForExit()
    $out = ''
    $err = ''
    if ($Run.So.Wait(10000)) { $out = $Run.So.Result }
    if ($Run.Se.Wait(10000)) { $err = $Run.Se.Result }
    return [pscustomobject]@{ Code = $Run.P.ExitCode; Out = $out; Err = $err }
}

function Invoke-Wrapper([string[]]$WrapperArgs, [hashtable]$EnvVars = @{}, [string]$Touch = '') {
    return (Complete-Proc (Start-Wrapper $WrapperArgs $EnvVars) 100 $Touch)
}

function Invoke-Native([string]$Exe, [string[]]$NativeArgs, [string]$Cwd) {
    return (Complete-Proc (Start-Proc $Exe $NativeArgs $Cwd @{}) 30)
}

function Get-ChildCommand([string]$ScriptName, [string[]]$Extra = @()) {
    return (@($psExe, '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $binDir $ScriptName)) + $Extra)
}

function New-LockFile([string]$Path, [string]$Token, [string]$HostName, [int]$AgeSeconds, [string]$Shell = '', [string]$OwnerPid = '1') {
    [void][IO.Directory]::CreateDirectory((Split-Path -Parent $Path))
    $text = "feat/x`ntoken=$Token`nhost=$HostName`nuser=u`npid=$OwnerPid`nstarted=2027-01-02T16:00:00Z`nstarted_epoch=1798905600`ncommand=make test`n"
    if ($Shell -ne '') { $text += "shell=$Shell`n" }
    [IO.File]::WriteAllText($Path, $text)
    [IO.File]::SetLastWriteTimeUtc($Path, [DateTime]::UtcNow.AddSeconds(0 - $AgeSeconds))
    return $text
}

function Get-LockPath { return (Join-Path $script:TLock 'heavy.lock') }

function Get-DirFiles { return @(Get-ChildItem -Force -LiteralPath $script:TLock -ErrorAction SilentlyContinue) }

function Find-GitBash {
    $roots = @($env:ProgramFiles, ${env:ProgramFiles(x86)}, (Join-Path $env:LOCALAPPDATA 'Programs')) | Where-Object { $_ }
    foreach ($r in $roots) {
        $c = Join-Path $r 'Git\bin\bash.exe'
        if ([IO.File]::Exists($c)) { return $c }
    }
    $git = Get-Command git -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($null -ne $git) {
        $c = [IO.Path]::GetFullPath((Join-Path (Split-Path -Parent $git.Source) '..\bin\bash.exe'))
        if ([IO.File]::Exists($c) -and $c -notmatch 'System32') { return $c }
    }
    return $null
}

# ---------------------------------------------------------------- tests

Test-Case 'quoting follows the CommandLineToArgvW rules' {
    $cases = @(
        @('a', 'a'),
        @('a b', '"a b"'),
        @('', '""'),
        @('a\b', 'a\b'),
        @('C:\x y\', '"C:\x y\\"'),
        @('say "hi"', '"say \"hi\""'),
        @(('q' + ('\' * 2) + '"'), ('"q' + ('\' * 5) + '""'))
    )
    foreach ($c in $cases) {
        $got = ConvertTo-ArgWord $c[0]
        Assert-That ($got -ceq $c[1]) ("for [" + $c[0] + "] got [" + $got + "] want [" + $c[1] + "]")
    }
    Assert-That ((ConvertTo-CommandLine @('a b', 'c')) -ceq '"a b" c') 'command line of two words'
}

Test-Case 'random wait stays in min..max and reaches both ends' {
    $seen = @{}
    for ($i = 0; $i -lt 400; $i++) {
        $v = Get-RandomInt 1 3
        Assert-That ($v -ge 1 -and $v -le 3) "value $v out of range"
        $seen[[int]$v] = $true
    }
    Assert-That ($seen.Count -eq 3) 'not all of 1, 2, 3 were seen in 400 draws'
    Assert-That ((Get-RandomInt 5 5) -eq 5) 'min = max'
}

Test-Case 'file format, job environment and folder cleanliness' {
    $r = Invoke-Wrapper (Get-ChildCommand 'capture.ps1') @{
        NIGHTAGENT_LOCK_COMMAND = 'make test'; NIGHTAGENT_JOBS = '2'; GOMAXPROCS = '1'; GIT_CEILING_DIRECTORIES = $tmp
    }
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    $bytes = [IO.File]::ReadAllBytes((Join-Path $script:TWork 'captured.lock'))
    Assert-That (-not ($bytes.Length -ge 3 -and $bytes[0] -eq 0xEF -and $bytes[1] -eq 0xBB -and $bytes[2] -eq 0xBF)) 'BOM found'
    Assert-That (-not ($bytes -contains 13)) 'CR found'
    Assert-That ($bytes[$bytes.Length - 1] -eq 10) 'no final LF'
    $lines = [Text.Encoding]::UTF8.GetString($bytes).TrimEnd([char]10) -split "`n"
    Assert-That ($lines.Count -eq 9) ("expected 9 lines, got " + $lines.Count)
    Assert-That ($lines[0] -ceq (Split-Path -Leaf $script:TWork)) ("branch line [" + $lines[0] + "]")
    Assert-That ($lines[1] -cmatch '^token=[0-9a-f]{32}$') 'token line'
    Assert-That ($lines[2] -ieq ('host=' + [Environment]::MachineName)) 'host line'
    Assert-That ($lines[3] -ieq ('user=' + [Environment]::UserName)) 'user line'
    Assert-That ($lines[4] -cmatch '^pid=[0-9]+$') 'pid line'
    Assert-That ($lines[5] -cmatch '^started=[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$') 'started line'
    Assert-That ($lines[6] -cmatch '^started_epoch=[0-9]{10}$') 'started_epoch line'
    Assert-That ($lines[7] -ceq 'command=make test') 'command line'
    Assert-That ($lines[8] -ceq 'shell=powershell') 'shell line'
    $token = $lines[1].Substring(6)
    $envLines = [IO.File]::ReadAllLines((Join-Path $script:TWork 'env.txt'))
    Assert-That ($envLines -contains "HELD=$token") 'NIGHTAGENT_LOCK_HELD is not the token'
    Assert-That ($envLines -contains 'GOMAXPROCS=1') 'a smaller GOMAXPROCS of the caller must stay'
    foreach ($want in 'JOBS=2', 'NJOBS=2', 'RAYON=2', 'VITEST=2', 'LABEL=') {
        Assert-That ($envLines -contains $want) "job environment lacks $want"
    }
    Assert-That (@(Get-DirFiles).Count -eq 0) 'files left in the lock folder'
}

Test-Case 'branch from git, and the short id when detached' {
    if ($null -eq (Get-Command git -CommandType Application -ErrorAction SilentlyContinue)) { Skip-Case 'git not found' }
    $null = Invoke-Native 'git' @('init', '-q') $script:TWork
    $null = Invoke-Native 'git' @('symbolic-ref', 'HEAD', 'refs/heads/feat/t') $script:TWork
    $r = Invoke-Wrapper (Get-ChildCommand 'capture.ps1')
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    $first = [IO.File]::ReadAllLines((Join-Path $script:TWork 'captured.lock'))[0]
    Assert-That ($first -ceq 'feat/t') "branch line [$first]"
    $null = Invoke-Native 'git' @('-c', 'user.name=t', '-c', 'user.email=t@example.com', 'commit', '-q', '--allow-empty', '-m', 'x') $script:TWork
    $null = Invoke-Native 'git' @('checkout', '-q', '--detach') $script:TWork
    $short = (Invoke-Native 'git' @('rev-parse', '--short', 'HEAD') $script:TWork).Out.Trim()
    Remove-Item -LiteralPath (Join-Path $script:TWork 'captured.lock')
    $r = Invoke-Wrapper (Get-ChildCommand 'capture.ps1')
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    $first = [IO.File]::ReadAllLines((Join-Path $script:TWork 'captured.lock'))[0]
    Assert-That ($first -ceq $short) "detached branch line [$first], want [$short]"
}

Test-Case 'the lock is gone after success and after exit code 7' {
    $r = Invoke-Wrapper (Get-ChildCommand 'quick.ps1')
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    Assert-That (@(Get-DirFiles).Count -eq 0) 'files left after success'
    $r = Invoke-Wrapper (Get-ChildCommand 'exit7.ps1')
    Assert-That ($r.Code -eq 7) ("exit " + $r.Code + ", want 7")
    Assert-That (@(Get-DirFiles).Count -eq 0) 'files left after exit code 7'
}

Test-Case 'five at once never overlap' {
    $runs = @(1..5 | ForEach-Object { Start-Wrapper (Get-ChildCommand 'overlap.ps1' @("w$_")) })
    $n = 0
    foreach ($run in $runs) {
        $n++
        $r = Complete-Proc $run 110
        Assert-That ($r.Code -eq 0) ("wrapper $n exit " + $r.Code + ": " + $r.Err)
    }
    Assert-That (@(Get-ChildItem -LiteralPath $script:TWork -Filter 'overlap-*').Count -eq 0) 'two jobs ran at the same time'
    Assert-That (@(Get-ChildItem -LiteralPath $script:TWork -Filter 'done-*').Count -eq 5) 'not all five jobs ran'
    Assert-That (@(Get-DirFiles).Count -eq 0) 'files left in the lock folder'
}

Test-Case 'killed wrapper: the child dies, the file stays, the next caller resets it' {
    $pidFile = Join-Path $script:TWork 'child.pid'
    $run = Start-Wrapper (Get-ChildCommand 'sleeper.ps1' @('60')) @{ T_PIDFILE = $pidFile }
    Assert-That (Wait-Until { [IO.File]::Exists($pidFile) -and (Get-Item -LiteralPath $pidFile).Length -gt 0 } 40) 'the job did not start'
    $childPid = [int]([IO.File]::ReadAllText($pidFile).Trim())
    Stop-Process -Id $run.P.Id -Force
    $run.P.WaitForExit()
    Assert-That (Wait-Until { -not (Test-Alive $childPid) } 15) 'the child outlived the killed wrapper'
    Assert-That ([IO.File]::Exists((Get-LockPath))) 'the lock file should stay'
    $r = Invoke-Wrapper (Get-ChildCommand 'quick.ps1')
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    Assert-That ($r.Err -match 'reset the lock of') 'the dead owner was not reported as reset'
}

Test-Case 'token replaced mid-run: job stopped, exit 76, other file untouched' {
    $pidFile = Join-Path $script:TWork 'child.pid'
    $run = Start-Wrapper (Get-ChildCommand 'sleeper.ps1' @('60')) @{ T_PIDFILE = $pidFile }
    Assert-That (Wait-Until { [IO.File]::Exists($pidFile) -and (Get-Item -LiteralPath $pidFile).Length -gt 0 } 40) 'the job did not start'
    $childPid = [int]([IO.File]::ReadAllText($pidFile).Trim())
    $lock = Get-LockPath
    [IO.File]::Delete($lock)
    $text = "feat/other`ntoken=" + ('b' * 32) + "`nhost=OTHERHOST`nuser=u`npid=1`nstarted=2027-01-02T16:00:00Z`nstarted_epoch=1798905600`ncommand=make x`n"
    [IO.File]::WriteAllText($lock, $text)
    $r = Complete-Proc $run 40
    Assert-That ($r.Code -eq 76) ("exit " + $r.Code + ", want 76: " + $r.Err)
    Assert-That ($r.Err -match 'lock lost') 'no "lock lost" message'
    Assert-That (Wait-Until { -not (Test-Alive $childPid) } 15) 'the job was not stopped'
    Assert-That ([IO.File]::ReadAllText($lock) -ceq $text) 'the other lock file was touched'
}

Test-Case 'fresh lock of another host waits; an old one is reset; --status' {
    $lock = Get-LockPath
    $text = New-LockFile $lock ('a' * 32) 'OTHERHOST' 0
    $run = Start-Wrapper (Get-ChildCommand 'quick.ps1') @{ NIGHTAGENT_LOCK_MAX_WAIT = '2' }
    $r = Complete-Proc $run 60 $lock
    Assert-That ($r.Code -eq 75) ("exit " + $r.Code + ", want 75: " + $r.Err)
    Assert-That ($r.Err -match 'waiting for feat/x \(make test\), held for [0-9]+s; trying again in [12]s') ("waiting line: " + $r.Err)
    Assert-That ([IO.File]::ReadAllText($lock) -ceq $text) 'the waiting caller changed the file'
    $s = Invoke-Wrapper @('--status')
    Assert-That ($s.Out -match 'token=a{32}' -and $s.Out -match 'host=OTHERHOST') ("status: " + $s.Out)
    [IO.File]::SetLastWriteTimeUtc($lock, [DateTime]::UtcNow.AddSeconds(-600))
    $r = Invoke-Wrapper (Get-ChildCommand 'quick.ps1')
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    Assert-That ($r.Err -match 'reset the lock of feat/x \(make test\): not updated for [0-9]+s') ("reset line: " + $r.Err)
    Assert-That (-not [IO.File]::Exists($lock)) 'lock still there'
    $s = Invoke-Wrapper @('-Status')
    Assert-That ($s.Out.Trim() -ceq 'free') ("status: " + $s.Out)
}

Test-Case 'a fresh lock of a dead PowerShell owner on this host is not reset' {
    $gone = Start-Proc $psExe @('-NoProfile', '-Command', 'exit 0') $script:TWork @{}
    [void](Complete-Proc $gone 30)
    $lock = Get-LockPath
    $text = New-LockFile $lock ('f' * 32) ([Environment]::MachineName) 0 'powershell' ([string]$gone.P.Id)
    $run = Start-Wrapper (Get-ChildCommand 'quick.ps1') @{ NIGHTAGENT_LOCK_MAX_WAIT = '1' }
    $r = Complete-Proc $run 60 $lock
    Assert-That ($r.Code -eq 75) ("exit " + $r.Code + ", want 75: " + $r.Err)
    Assert-That ([IO.File]::ReadAllText($lock) -ceq $text) 'the fresh file was changed'
}

Test-Case 'a stale lock is not confirmed when less than the confirm time is left' {
    $lock = Get-LockPath
    $text = New-LockFile $lock ('9' * 32) 'OTHERHOST' 600
    $r = Invoke-Wrapper (Get-ChildCommand 'quick.ps1') @{ NIGHTAGENT_LOCK_MAX_WAIT = '1' }
    Assert-That ($r.Code -eq 75) ("exit " + $r.Code + ", want 75: " + $r.Err)
    Assert-That ([IO.File]::ReadAllText($lock) -ceq $text) 'the file was reset without time to confirm'
}

Test-Case 'an empty file is free' {
    [void][IO.Directory]::CreateDirectory($script:TLock)
    [IO.File]::WriteAllBytes((Get-LockPath), [byte[]]@())
    $r = Invoke-Wrapper (Get-ChildCommand 'quick.ps1')
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    Assert-That ($r.Err -notmatch 'waiting') 'it waited for an empty file'
}

Test-Case 'garbage is never trusted: occupied while young, reset when old' {
    [void][IO.Directory]::CreateDirectory($script:TLock)
    $lock = Get-LockPath
    [IO.File]::WriteAllText($lock, "hello world`n")
    $run = Start-Wrapper (Get-ChildCommand 'quick.ps1') @{ NIGHTAGENT_LOCK_MAX_WAIT = '2' }
    $r = Complete-Proc $run 60 $lock
    Assert-That ($r.Code -eq 75) ("exit " + $r.Code + ", want 75: " + $r.Err)
    Assert-That ([IO.File]::ReadAllText($lock) -ceq "hello world`n") 'garbage was changed'
    [IO.File]::SetLastWriteTimeUtc($lock, [DateTime]::UtcNow.AddSeconds(-600))
    $r = Invoke-Wrapper (Get-ChildCommand 'quick.ps1')
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    Assert-That ($r.Err -match 'reset the lock') 'old garbage was not reset'
}

Test-Case '-Reap and --reap' {
    $lock = Get-LockPath
    [void](New-LockFile $lock ('c' * 32) 'OTHERHOST' 600)
    $r = Invoke-Wrapper @('-Reap')
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    Assert-That ($r.Err -match 'reset the lock of feat/x') ("reap line: " + $r.Err)
    Assert-That (-not [IO.File]::Exists($lock)) 'lock still there'
    $r = Invoke-Wrapper @('--reap')
    Assert-That ($r.Code -eq 0 -and $r.Err.Trim() -eq '') ("nothing to do, but: " + $r.Err)
}

Test-Case 'two reapers: exactly one resets' {
    $lock = Get-LockPath
    [void](New-LockFile $lock ('d' * 32) 'OTHERHOST' 600)
    $one = Start-Wrapper @('--reap')
    $two = Start-Wrapper @('--reap')
    $r1 = Complete-Proc $one 60
    $r2 = Complete-Proc $two 60
    Assert-That ($r1.Code -eq 0 -and $r2.Code -eq 0) ("exit codes " + $r1.Code + " and " + $r2.Code)
    $count = ([regex]::Matches($r1.Err + $r2.Err, 'reset the lock of')).Count
    Assert-That ($count -eq 1) "reset reported $count times"
    Assert-That (-not [IO.File]::Exists($lock)) 'lock still there'
    Assert-That (@(Get-DirFiles).Count -eq 0) 'claim files left'
}

Test-Case 'claims: one of many removes the lock, and a claim that goes away breaks nobody' {
    # Runspaces start together, processes do not: this is where the race shows.
    $lock = Get-LockPath
    $code = {
        param($Script, $Lock, $Id, $Gate)
        . $Script
        $script:Cfg = @{ Beat = 1; Stale = 3; Min = 1; Max = 2; Grace = 2; Test = $true }
        $script:LockDir = [IO.Path]::GetDirectoryName($Lock)
        $script:LockPath = $Lock
        [void]$Gate.SignalAndWait(20000)
        try { if (Remove-LockOf $Id $null) { 'removed' } else { 'left alone' } } catch { 'error: ' + $_.Exception.Message }
    }
    for ($round = 0; $round -lt 15; $round++) {
        $id = ('{0:x2}' -f ($round + 16)) * 16
        [void](New-LockFile $lock $id 'OTHERHOST' 600)
        $gate = New-Object Threading.Barrier 6
        $shells = @(1..6 | ForEach-Object {
            $ps = [PowerShell]::Create()
            [void]$ps.AddScript($code.ToString()).AddArgument($wrapper).AddArgument($lock).AddArgument($id).AddArgument($gate)
            @{ Ps = $ps; Run = $ps.BeginInvoke() }
        })
        $said = @($shells | ForEach-Object { $_.Ps.EndInvoke($_.Run); $_.Ps.Dispose() })
        Assert-That (@($said | Where-Object { $_ -like 'error*' }).Count -eq 0) ($said -join '; ')
        Assert-That (@($said | Where-Object { $_ -eq 'removed' }).Count -eq 1) ("round ${round}: " + ($said -join '; '))
        Assert-That (@(Get-DirFiles).Count -eq 0) 'files left'
    }
}

Test-Case 'the owner gives the lock back though a reaper has the claim for a moment' {
    $lock = Get-LockPath
    $pidFile = Join-Path $script:TWork 'child.pid'
    $run = Start-Wrapper (Get-ChildCommand 'sleeper.ps1' @('2')) @{ T_PIDFILE = $pidFile }
    Assert-That (Wait-Until { [IO.File]::Exists($pidFile) -and (Get-Item -LiteralPath $pidFile).Length -gt 0 } 40) 'the job did not start'
    $childPid = [int]([IO.File]::ReadAllText($pidFile).Trim())
    $token = [regex]::Match([IO.File]::ReadAllText($lock), 'token=([0-9a-f]+)').Groups[1].Value
    $claim = $lock + '.claim.' + $token + '.1'
    [IO.File]::WriteAllText($claim, '')
    [void](Wait-Until { [IO.File]::SetLastWriteTimeUtc($claim, [DateTime]::UtcNow); -not (Test-Alive $childPid) } 30)
    Start-Sleep -Seconds 1
    [IO.File]::Delete($claim)
    $r = Complete-Proc $run 40
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    Assert-That (-not [IO.File]::Exists($lock)) 'the lock file stayed'
}

Test-Case 'MAX_WAIT: 75 when it runs out, 64 for a bad value' {
    $lock = Get-LockPath
    [void](New-LockFile $lock ('e' * 32) 'OTHERHOST' 0)
    $run = Start-Wrapper (Get-ChildCommand 'quick.ps1') @{ NIGHTAGENT_LOCK_MAX_WAIT = '1' }
    $r = Complete-Proc $run 60 $lock
    Assert-That ($r.Code -eq 75) ("exit " + $r.Code + ", want 75: " + $r.Err)
    Assert-That ($r.Err -match '^heavy-lock: ' -or $r.Err -match "`nheavy-lock: ") 'messages must start with heavy-lock: '
    $r = Invoke-Wrapper (Get-ChildCommand 'quick.ps1') @{ NIGHTAGENT_LOCK_MAX_WAIT = 'abc' }
    Assert-That ($r.Code -eq 64) ("exit " + $r.Code + ", want 64")
}

Test-Case 'DISABLE=1 passes through, DISABLE=0 does not' {
    $r = Invoke-Wrapper (Get-ChildCommand 'exit7.ps1') @{ NIGHTAGENT_LOCK_DISABLE = '1' }
    Assert-That ($r.Code -eq 7) ("exit " + $r.Code + ", want 7")
    Assert-That ($r.Err -eq '') ("output with DISABLE=1: " + $r.Err)
    Assert-That (-not [IO.Directory]::Exists($script:TLock)) 'DISABLE=1 made the folder'
    $r = Invoke-Wrapper (Get-ChildCommand 'quick.ps1') @{ NIGHTAGENT_LOCK_DISABLE = '0' }
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    Assert-That ([IO.Directory]::Exists($script:TLock)) 'DISABLE=0 must not pass through'
    Assert-That ($r.Err -match 'only 1') ("no warning: " + $r.Err)
}

Test-Case 'a nested call runs directly' {
    $inner = @($psExe, '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $wrapper, '--') + (Get-ChildCommand 'marker.ps1')
    $r = Invoke-Wrapper $inner @{ NIGHTAGENT_LOCK_MAX_WAIT = '5' }
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    $held = [IO.File]::ReadAllText((Join-Path $script:TWork 'marker.txt'))
    Assert-That ($held -cmatch '^[0-9a-f]{32}$') "the inner job saw HELD=[$held]"
    Assert-That (@(Get-DirFiles).Count -eq 0) 'files left in the lock folder'
}

Test-Case 'arguments with spaces, quotes and trailing backslashes arrive unchanged' {
    $tricky = @('a b', 'say "hi"', 'C:\x y\', '-run', '--cpus', '2', 'tail\\', 'q"uote', "it's", '100%', 'a&b', 'x y\\"z')
    $r = Invoke-Wrapper (Get-ChildCommand 'echo.ps1' $tricky)
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
    $got = @([IO.File]::ReadAllLines((Join-Path $script:TWork 'args.txt')))
    $want = @($tricky | ForEach-Object { '[' + $_ + ']' })
    Assert-That ($got.Count -eq $want.Count) ("got " + $got.Count + " arguments, want " + $want.Count)
    for ($i = 0; $i -lt $want.Count; $i++) {
        Assert-That ($got[$i] -ceq $want[$i]) ("argument $i is " + $got[$i] + ", want " + $want[$i])
    }
}

Test-Case 'the job inherits a redirected stdout and stderr' {
    $out = Join-Path $script:TWork 'out.txt'
    $err = Join-Path $script:TWork 'err.txt'
    $saved = @{}
    foreach ($kv in (Get-BaseEnv @{}).GetEnumerator()) {
        $saved[$kv.Key] = [Environment]::GetEnvironmentVariable($kv.Key)
        [Environment]::SetEnvironmentVariable($kv.Key, [string]$kv.Value)
    }
    try {
        $all = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $wrapper) + (Get-ChildCommand 'say.ps1')
        $p = Start-Process -FilePath $psExe -ArgumentList (ConvertTo-CommandLine $all) -WorkingDirectory $script:TWork `
            -RedirectStandardOutput $out -RedirectStandardError $err -NoNewWindow -Wait -PassThru
    } finally {
        foreach ($k in $saved.Keys) { [Environment]::SetEnvironmentVariable($k, $saved[$k]) }
    }
    Assert-That ($p.ExitCode -eq 0) ("exit " + $p.ExitCode)
    Assert-That ([IO.File]::ReadAllText($out) -match 'child says out') 'the child text is not in the redirected stdout'
    Assert-That ([IO.File]::ReadAllText($err) -match 'child says err') 'the child text is not in the redirected stderr'
}

Test-Case 'a .cmd command runs through cmd.exe' {
    if (-not $script:IsWin) { Skip-Case 'Windows only' }
    $dir = Join-Path $script:TWork 'cmd dir'
    New-Item -ItemType Directory -Path $dir | Out-Null
    $file = Join-Path $dir 'my tool.cmd'
    [IO.File]::WriteAllText($file, "@echo off`r`necho got:%1:%~2:>`"%T_WORK%\cmd.txt`"`r`nexit /b 5`r`n")
    $r = Invoke-Wrapper @($file, 'one', 'two words')
    Assert-That ($r.Code -eq 5) ("exit " + $r.Code + ", want 5: " + $r.Err)
    $got = [IO.File]::ReadAllText((Join-Path $script:TWork 'cmd.txt')).Trim()
    Assert-That ($got -ceq 'got:one:two words:') "the batch file saw [$got]"
}

Test-Case 'Git Bash holds the lock: the PowerShell wrapper respects it' {
    if (-not $script:IsWin) { Skip-Case 'Windows only' }
    $bash = Find-GitBash
    if ($null -eq $bash) { Skip-Case 'bash.exe of Git not found' }
    if (-not [IO.File]::Exists($shellWrapper)) { Skip-Case 'heavy-lock.sh not found' }
    $sh = Get-BaseEnv @{ NIGHTAGENT_LOCK_DIR = $script:TLock.Replace('\', '/') }
    $held = Start-Proc $bash @($shellWrapper.Replace('\', '/'), 'sleep', '6') $script:TWork $sh
    $lock = Get-LockPath
    Assert-That (Wait-Until { [IO.File]::Exists($lock) } 30) 'bash did not take the lock'
    $r = Invoke-Wrapper (Get-ChildCommand 'quick.ps1') @{ NIGHTAGENT_LOCK_MAX_WAIT = '2' }
    Assert-That ($r.Code -eq 75) ("exit " + $r.Code + ", want 75: " + $r.Err)
    $b = Complete-Proc $held 60
    Assert-That ($b.Code -eq 0) ("bash wrapper exit " + $b.Code + ": " + $b.Err)
    $r = Invoke-Wrapper (Get-ChildCommand 'quick.ps1')
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
}

Test-Case 'the PowerShell wrapper holds the lock: Git Bash respects it' {
    if (-not $script:IsWin) { Skip-Case 'Windows only' }
    $bash = Find-GitBash
    if ($null -eq $bash) { Skip-Case 'bash.exe of Git not found' }
    if (-not [IO.File]::Exists($shellWrapper)) { Skip-Case 'heavy-lock.sh not found' }
    $pidFile = Join-Path $script:TWork 'child.pid'
    $held = Start-Wrapper (Get-ChildCommand 'sleeper.ps1' @('6')) @{ T_PIDFILE = $pidFile }
    Assert-That (Wait-Until { [IO.File]::Exists($pidFile) -and (Get-Item -LiteralPath $pidFile).Length -gt 0 } 40) 'the job did not start'
    $sh = Get-BaseEnv @{ NIGHTAGENT_LOCK_DIR = $script:TLock.Replace('\', '/'); NIGHTAGENT_LOCK_MAX_WAIT = '2' }
    $b = Complete-Proc (Start-Proc $bash @($shellWrapper.Replace('\', '/'), 'true') $script:TWork $sh) 60
    Assert-That ($b.Code -eq 75) ("bash wrapper exit " + $b.Code + ", want 75: " + $b.Err)
    $r = Complete-Proc $held 60
    Assert-That ($r.Code -eq 0) ("exit " + $r.Code + ": " + $r.Err)
}

try { Remove-Item -LiteralPath $tmp -Recurse -Force } catch { [Console]::Error.WriteLine('could not remove ' + $tmp + ': ' + $_.Exception.Message) }
[Console]::Out.WriteLine(("done in {0:N0}s, {1} failed" -f $clock.Elapsed.TotalSeconds, $script:Failures))
if ($script:Failures -gt 0) { exit 1 }
exit 0
