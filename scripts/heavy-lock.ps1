# heavy-lock.ps1: one heavy job (build, test, compile) at a time per machine.
# Windows PowerShell 5.1 and PowerShell 7. Same contract and file format as
# heavy-lock.sh, so a bash and a PowerShell session on one machine that use the
# same folder exclude each other.
#
#   powershell -NoProfile -ExecutionPolicy Bypass -File scripts\heavy-lock.ps1 [--] COMMAND [ARG...]
#   ... -Reap | --reap      reset a stale lock once, then end
#   ... -Status | --status  print the lock file, or "free"
#
# Differences from the shell version, all forced by Windows:
# - Job Objects take the place of the process group and the watchdog (see
#   Initialize-JobObjects). There is no TERM: a job that must stop is killed,
#   except after Ctrl+C, where it gets the grace time to end on its own.
# - After Ctrl+C the exit code is whatever PowerShell gives, not 130.
# - stdin is inherited as it is.
# - The file has one extra last line, shell=powershell: it tells a PowerShell
#   owner (pid can be checked here) from a Git Bash owner (MSYS pid, invisible
#   here, so treated as alive until stale). Readers ignore unknown lines.
# - .cmd and .bat commands run through cmd.exe /d /s /c. Arguments with a double
#   quote or a percent sign do not survive cmd.exe; quote them yourself or call
#   the real program. .ps1 commands are not run: call powershell -File.
# - Dot-sourcing the file only defines the functions (for the tests).

Set-StrictMode -Version 2
$ErrorActionPreference = 'Stop'

$script:IsWin = ([IO.Path]::DirectorySeparatorChar -eq '\')
$script:EpochBase = New-Object DateTime 1970, 1, 1, 0, 0, 0, ([DateTimeKind]::Utc)
$script:HostName = [Environment]::MachineName
$script:UserName = [Environment]::UserName
$script:State = @{ MaybeHeld = $false; Lost = $false }
$script:MaxWait = $null
$script:Begin = [DateTime]::UtcNow
$script:Seen = $null
$script:ExitCode = 0
$script:Cfg = $null
$script:LockDir = ''
$script:LockPath = ''

# JOBOBJECT_EXTENDED_LIMIT_INFORMATION is 144 bytes on x64 and 112 on x86;
# LimitFlags sits at offset 16 in both, so a plain buffer does.
$script:JobSource = @'
using System;
using System.Runtime.InteropServices;
public static class HeavyLockJob {
    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern IntPtr CreateJobObjectW(IntPtr attrs, string name);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool SetInformationJobObject(IntPtr job, int cls, IntPtr info, uint size);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool AssignProcessToJobObject(IntPtr job, IntPtr process);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool TerminateJobObject(IntPtr job, uint code);
    [DllImport("kernel32.dll")]
    static extern bool CloseHandle(IntPtr handle);
    // A job whose last handle closing kills every process in it. 0 = failed.
    public static long Create() {
        IntPtr job = CreateJobObjectW(IntPtr.Zero, null);
        if (job == IntPtr.Zero) return 0;
        int size = IntPtr.Size == 8 ? 144 : 112;
        IntPtr buf = Marshal.AllocHGlobal(size);
        try {
            for (int i = 0; i < size; i++) Marshal.WriteByte(buf, i, 0);
            Marshal.WriteInt32(buf, 16, 0x2000); // JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
            if (!SetInformationJobObject(job, 9, buf, (uint)size)) { CloseHandle(job); return 0; }
        } finally {
            Marshal.FreeHGlobal(buf);
        }
        return job.ToInt64();
    }
    public static bool Assign(long job, long process) { return AssignProcessToJobObject(new IntPtr(job), new IntPtr(process)); }
    public static void Kill(long job) { TerminateJobObject(new IntPtr(job), 1); }
    public static void Close(long job) { CloseHandle(new IntPtr(job)); }
}
'@

function Remove-Control([string]$Text) {
    if ($null -eq $Text) { return '' }
    return [regex]::Replace($Text, '[\x00-\x1f\x7f-\x9f]', ' ')
}

function Limit-Text([string]$Text) {
    $t = Remove-Control $Text
    if ($t.Length -gt 200) { $t = $t.Substring(0, 200) }
    return $t
}

function Write-Msg([string]$Text) {
    [Console]::Error.WriteLine('heavy-lock: ' + (Remove-Control $Text))
}

# Exit codes travel as an exception, so that every finally block runs.
function Stop-Script([int]$Code, [string]$Message) {
    if ($Message) { Write-Msg $Message }
    throw "heavy-lock-exit:$Code"
}

function ConvertTo-Epoch([DateTime]$Date) {
    return [long][Math]::Floor(($Date.ToUniversalTime() - $script:EpochBase).TotalSeconds)
}

# Git Bash writes /c/work/x; .NET needs C:\work\x.
function Convert-MsysPath([string]$Path) {
    if ($script:IsWin -and $Path -match '^/(?:cygdrive/)?([A-Za-z])(?:/(.*))?$') {
        return ($Matches[1].ToUpper() + ':\' + ($Matches[2] -replace '/', '\'))
    }
    return $Path
}

function Get-RandomBytes([int]$Count) {
    $b = New-Object byte[] $Count
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($b) } finally { $rng.Dispose() }
    return ,$b
}

# Uniform number in Min..Max, both inclusive, without modulo bias.
function Get-RandomInt([int]$Min, [int]$Max) {
    if ($Max -le $Min) { return $Min }
    $span = [long]($Max - $Min + 1)
    $top = 4294967296L - (4294967296L % $span)
    do {
        $v = [long][BitConverter]::ToUInt32((Get-RandomBytes 4), 0)
    } while ($v -ge $top)
    return [int]($Min + ($v % $span))
}

function New-Token {
    return [BitConverter]::ToString((Get-RandomBytes 16)).Replace('-', '').ToLowerInvariant()
}

# Sleeps in short slices so that Ctrl+C is handled at once.
function Wait-Seconds([double]$Seconds) {
    $end = [DateTime]::UtcNow.AddSeconds($Seconds)
    while ($true) {
        $left = ($end - [DateTime]::UtcNow).TotalMilliseconds
        if ($left -le 0) { break }
        Start-Sleep -Milliseconds ([int][Math]::Min(200, [Math]::Ceiling($left)))
    }
}

# CommandLineToArgvW rules: backslashes are literal unless they precede a quote.
function ConvertTo-ArgWord([string]$Arg) {
    if ($Arg.Length -gt 0 -and $Arg -notmatch '[\s"]') { return $Arg }
    $quoted = $Arg -replace '(\\*)"', '$1$1\"'
    return ('"' + ($quoted -replace '(\\+)$', '$1$1') + '"')
}

function ConvertTo-CommandLine([string[]]$Words) {
    return (@($Words | ForEach-Object { ConvertTo-ArgWord $_ }) -join ' ')
}

# For cmd.exe: quote only what cmd would split or act on. Double quotes and
# percent signs inside an argument are not handled (see the header).
function ConvertTo-CmdWord([string]$Arg) {
    if ($Arg.Length -gt 0 -and $Arg -notmatch '[\s"&|<>^()%!,;=]') { return $Arg }
    return ConvertTo-ArgWord $Arg
}

function Resolve-Command([string]$Name) {
    $found = Get-Command -Name $Name -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($null -eq $found) { Stop-Script 127 ("command not found: " + (Remove-Control $Name)) }
    return [string]$found.Source
}

function New-StartInfo([string]$Path, [string[]]$CmdArgs) {
    $psi = New-Object Diagnostics.ProcessStartInfo
    $psi.UseShellExecute = $false
    if ($Path -match '\.(cmd|bat)$') {
        $psi.FileName = @($env:ComSpec, 'cmd.exe') | Where-Object { $_ } | Select-Object -First 1
        $words = @(ConvertTo-CmdWord $Path) + @($CmdArgs | ForEach-Object { ConvertTo-CmdWord $_ })
        # /s strips the outer pair of quotes and keeps the rest as it is.
        $psi.Arguments = '/d /s /c "' + ($words -join ' ') + '"'
    } else {
        $psi.FileName = $Path
        $psi.Arguments = ConvertTo-CommandLine $CmdArgs
    }
    return $psi
}

function Get-LockConfig {
    $c = @{ Beat = 30; Stale = 120; Min = 10; Max = 20; Grace = 10; Test = $false }
    $t = $env:NIGHTAGENT_LOCK_TEST_TIMES
    if (-not $t) { return $c }
    $p = @($t.Trim() -split '\s+')
    if ($p.Count -ne 5 -or @($p | Where-Object { $_ -notmatch '^[0-9]{1,6}$' }).Count -gt 0) {
        Stop-Script 64 'NIGHTAGENT_LOCK_TEST_TIMES needs five whole numbers: beat stale min max grace'
    }
    $names = 'Beat', 'Stale', 'Min', 'Max', 'Grace'
    for ($i = 0; $i -lt 5; $i++) { $c[$names[$i]] = [int]$p[$i] }
    if ($c.Beat -lt 1 -or $c.Stale -lt 1 -or $c.Min -gt $c.Max) {
        Stop-Script 64 'NIGHTAGENT_LOCK_TEST_TIMES: beat and stale must be at least 1, min at most max'
    }
    $c.Test = $true
    return $c
}

function Set-LockDir {
    $dir = $env:NIGHTAGENT_LOCK_DIR
    if (-not $dir) {
        $home2 = @($env:HOME, $env:USERPROFILE) | Where-Object { $_ } | Select-Object -First 1
        if (-not $home2) { Stop-Script 78 'no HOME and no NIGHTAGENT_LOCK_DIR: cannot choose a folder' }
        $dir = Join-Path (Join-Path (Convert-MsysPath $home2) '.tmp') 'nightagent'
    }
    $script:LockDir = [IO.Path]::GetFullPath((Convert-MsysPath $dir))
    $script:LockPath = Join-Path $script:LockDir 'heavy.lock'
}

function Initialize-LockDir {
    # The default folder is under the user profile, which Windows already closes
    # to other users; a folder given by NIGHTAGENT_LOCK_DIR is the caller's choice.
    try {
        [void][IO.Directory]::CreateDirectory($script:LockDir)
    } catch {
        Stop-Script 78 ("cannot create " + $script:LockDir + ": " + $_.Exception.Message)
    }
}

function ConvertFrom-MaxWait {
    $m = $env:NIGHTAGENT_LOCK_MAX_WAIT
    if (-not $m) { return $null }
    if ($m -cnotmatch '^[0-9]{1,9}$') { Stop-Script 64 'NIGHTAGENT_LOCK_MAX_WAIT must be whole seconds' }
    return [double]$m
}

function Get-JobCap {
    $j = $env:NIGHTAGENT_JOBS
    if (-not $j) { return [int][Math]::Max(1, [Math]::Floor([Environment]::ProcessorCount / 2)) }
    if ($j -cnotmatch '^[1-9][0-9]{0,5}$') { Stop-Script 64 'NIGHTAGENT_JOBS must be a positive integer' }
    return [int]$j
}

function Get-GitLine([string[]]$GitArgs) {
    # Any failure (no git, not a repository) just means "use the next fallback".
    try {
        $psi = New-Object Diagnostics.ProcessStartInfo 'git', (ConvertTo-CommandLine $GitArgs)
        $psi.UseShellExecute = $false
        $psi.RedirectStandardOutput = $true
        $psi.RedirectStandardError = $true
        $psi.CreateNoWindow = $true
        $p = [Diagnostics.Process]::Start($psi)
        $so = $p.StandardOutput.ReadToEndAsync()
        $null = $p.StandardError.ReadToEndAsync()
        if (-not $p.WaitForExit(10000)) {
            $p.Kill()
            return $null
        }
        $out = $so.Result.Trim()
        if ($p.ExitCode -ne 0 -or $out -eq '') { return $null }
        return (($out -split "`n")[0]).Trim()
    } catch {
        return $null
    }
}

function Get-BranchName {
    $b = Get-GitLine @('symbolic-ref', '--short', '-q', 'HEAD')
    if (-not $b) { $b = Get-GitLine @('rev-parse', '--short', 'HEAD') }
    if (-not $b) { $b = [IO.Path]::GetFileName((Get-Location).ProviderPath.TrimEnd('\', '/')) }
    if (-not $b) { return '?' }
    return (Limit-Text $b)
}

function New-LockText([string]$Token, [string]$Branch, [string]$Label) {
    $now = [DateTime]::UtcNow
    $stamp = $now.ToString("yyyy-MM-dd'T'HH:mm:ss'Z'", [Globalization.CultureInfo]::InvariantCulture)
    $lines = @(
        (Limit-Text $Branch), "token=$Token",
        ("host=" + (Limit-Text $script:HostName)), ("user=" + (Limit-Text $script:UserName)),
        "pid=$PID", "started=$stamp",
        ("started_epoch=" + (ConvertTo-Epoch $now)), ("command=" + (Limit-Text $Label)),
        'shell=powershell'
    )
    return (($lines -join "`n") + "`n")
}

function New-LockInfo {
    return [pscustomobject]@{
        Exists = $false; Valid = $false; Id = ''; Token = ''; Branch = '?'; Host = ''; Pid = ''
        Shell = ''; StartedEpoch = [long]-1; Command = '?'
        MtimeTicks = [long]0; MtimeEpoch = [long]0; Size = [long]0; Lines = @()
    }
}

function Get-Field($Kv, [string]$Key, [string]$Default = '') {
    if (-not $Kv.ContainsKey($Key)) { return $Default }
    return (Limit-Text ([string]$Kv[$Key])).Trim()
}

# Never throws for a missing file; a folder in its place is fatal (78).
# Repeated sharing errors also read as "not there": callers that act on that
# (the heartbeat) look again first.
function Read-Lock {
    $path = $script:LockPath
    if ([IO.Directory]::Exists($path)) { Stop-Script 78 "$path is a folder: remove it" }
    for ($try = 0; $try -lt 6; $try++) {
        $fs = $null
        try {
            $fs = New-Object IO.FileStream($path, [IO.FileMode]::Open, [IO.FileAccess]::Read, ([IO.FileShare]'ReadWrite, Delete'))
            $size = $fs.Length
            $buf = New-Object byte[] ([int][Math]::Min($size, 65536))
            $got = 0
            do {
                $n = $fs.Read($buf, $got, $buf.Length - $got)
                $got += $n
            } while ($n -gt 0 -and $got -lt $buf.Length)
            $mt = [IO.File]::GetLastWriteTimeUtc($path)
            if ($mt.Year -lt 1970) { return (New-LockInfo) }
            $text = [Text.Encoding]::UTF8.GetString($buf, 0, $got).TrimStart([char]0xFEFF)
            $lines = @(($text -split "`n") | ForEach-Object { $_.Replace("`r", '') })
            $kv = @{}
            for ($i = 1; $i -lt $lines.Count; $i++) {
                if ($lines[$i] -cmatch '^([a-z_]+)=(.*)$' -and -not $kv.ContainsKey($Matches[1])) {
                    $kv[$Matches[1]] = $Matches[2]
                }
            }
            $info = New-LockInfo
            $info.Exists = $true
            $info.MtimeTicks = [long]$mt.Ticks
            $info.MtimeEpoch = ConvertTo-Epoch $mt
            $info.Size = [long]$size
            $info.Id = "invalid-$($info.MtimeEpoch)-$size"
            $info.Lines = @($lines | Select-Object -First 50 | ForEach-Object { Remove-Control $_ })
            $token = Get-Field $kv 'token'
            if ($token -cmatch '^[0-9a-f]{16,64}$') {
                $info.Valid = $true
                $info.Id = $token
                $info.Token = $token
                $info.Branch = Limit-Text $lines[0]
                $info.Host = Get-Field $kv 'host'
                $info.Pid = Get-Field $kv 'pid'
                $info.Shell = Get-Field $kv 'shell'
                $info.Command = Get-Field $kv 'command' '?'
                $started = Get-Field $kv 'started_epoch'
                if ($started -match '^[0-9]{1,12}$') { $info.StartedEpoch = [long]$started }
            }
            return $info
        } catch [IO.FileNotFoundException] {
            return (New-LockInfo)
        } catch [IO.DirectoryNotFoundException] {
            return (New-LockInfo)
        } catch [IO.IOException], [UnauthorizedAccessException] {
            # A file that is being deleted answers "access denied" for a moment.
            Start-Sleep -Milliseconds 50
        } finally {
            if ($null -ne $fs) { $fs.Dispose() }
        }
    }
    return (New-LockInfo)
}

function Remove-Quietly([string]$Path) {
    try { [IO.File]::Delete($Path) } catch { Write-Msg ("could not remove " + $Path) }
}

function Remove-FileRetry([string]$Path) {
    for ($i = 0; $i -lt 20; $i++) {
        try {
            [IO.File]::Delete($Path)
            return
        } catch [IO.IOException], [UnauthorizedAccessException] {
            if ($i -ge 19) { throw }
            Start-Sleep -Milliseconds 50
        }
    }
}

# Puts Tmp at Target only when Target is absent. True = we won.
# File.Move is MoveFileEx without REPLACE_EXISTING: atomic on Windows. (On Linux
# .NET checks first and renames after, which is not atomic: good enough for the
# tests, not for use.)
function Move-Exclusive([string]$Tmp, [string]$Target) {
    for ($i = 0; $i -lt 20; $i++) {
        try {
            [IO.File]::Move($Tmp, $Target)
            return $true
        } catch [IO.IOException], [UnauthorizedAccessException] {
            $win32 = $_.Exception.HResult -band 0xFFFF
            if ($win32 -eq 80 -or $win32 -eq 183 -or (Test-Path -LiteralPath $Target)) { return $false }
            # 32 and 33: sharing; 5: the previous owner's file is still "delete pending".
            if ($i -ge 19 -or @(5, 32, 33) -notcontains $win32) { throw }
            Start-Sleep -Milliseconds 50
        }
    }
    return $false
}

function Publish-LockFile([string]$Token, [string]$Branch, [string]$Label) {
    $tmp = $script:LockPath + '.tmp.' + $Token
    $bytes = (New-Object Text.UTF8Encoding($false)).GetBytes((New-LockText $Token $Branch $Label))
    try {
        try {
            [IO.File]::WriteAllBytes($tmp, $bytes)
        } catch {
            Stop-Script 78 ("cannot write in " + $script:LockDir + ": " + $_.Exception.Message)
        }
        return (Move-Exclusive $tmp $script:LockPath)
    } finally {
        Remove-Quietly $tmp
    }
}

# The heart of the contract: only the holder of the claim for Id removes the
# file, and only when it still is the file it looked at. ExpectTicks = $null for
# the owner's own release, else the mtime seen when the decision was taken.
function Remove-LockOf([string]$Id, $ExpectTicks) {
    for ($n = 1; $n -le 20; $n++) {
        $claim = $script:LockPath + '.claim.' + $Id + '.' + $n
        $made = $false
        try {
            [IO.File]::Open($claim, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None).Dispose()
            $made = $true
        } catch [IO.IOException], [UnauthorizedAccessException] {
            # Somebody else has the claim, or just gave it back (then the name can
            # still be "delete pending"). Any other error shows up at the next try.
            Write-Verbose $_.Exception.Message
        }
        if ($made) {
            try {
                $cur = Read-Lock
                if ($cur.Exists -and $cur.Id -ceq $Id -and ($null -eq $ExpectTicks -or $cur.MtimeTicks -eq $ExpectTicks)) {
                    Remove-FileRetry $script:LockPath
                    return $true
                }
                return $false
            } finally {
                Remove-Quietly $claim
            }
        }
        # Someone else is removing Id. Only a claim older than the stale time
        # (its maker died) is stepped over.
        $time = [IO.File]::GetLastWriteTimeUtc($claim)
        # .NET answers 1601 for a file that is gone. Never go on to the next number
        # then: two live processes would hold a claim for the same lock.
        if ($time.Year -lt 1970) { return $false }
        if (([DateTime]::UtcNow - $time).TotalSeconds -le $script:Cfg.Stale) { return $false }
        $cur = Read-Lock
        if (-not $cur.Exists -or $cur.Id -cne $Id) { return $false }
    }
    return $false
}

function Remove-OldScratch {
    $limit = [DateTime]::UtcNow.AddDays(-1)
    $old = Get-ChildItem -LiteralPath $script:LockDir -Force |
        Where-Object { $_.Name -match '^heavy\.lock\.(claim|tmp)\.' -and $_.LastWriteTimeUtc -lt $limit }
    foreach ($f in $old) { Remove-Quietly $f.FullName }
}

function Test-OwnerAlive($L) {
    if ($L.Pid -notmatch '^[0-9]{1,9}$') { return $true }
    $p = Get-Process -Id ([int]$L.Pid) -ErrorAction SilentlyContinue
    if ($null -eq $p) { return $false }
    try {
        return (-not $p.HasExited)
    } catch {
        # No access to the process: it exists, so assume the owner lives.
        return $true
    }
}

function Reset-Lock($L, [bool]$Quiet) {
    $removed = Remove-LockOf $L.Id $L.MtimeTicks
    if ($removed -and -not $Quiet) {
        $age = [Math]::Max(0, (ConvertTo-Epoch ([DateTime]::UtcNow)) - $L.MtimeEpoch)
        Write-Msg ("reset the lock of " + $L.Branch + " (" + $L.Command + "): not updated for " + $age + "s")
    }
    return $removed
}

function Test-TimeLeft([double]$Need) {
    if ($null -eq $script:MaxWait) { return $true }
    return (($script:MaxWait - ([DateTime]::UtcNow - $script:Begin).TotalSeconds) -gt $Need)
}

# One beat plus 5 s (plus 1 s in tests) and nothing changed: the owner is gone.
# Not when MAX_WAIT ends sooner. Like Step-Lock, it leaves what it saw in $script:Seen.
function Confirm-Reset($L) {
    $need = $script:Cfg.Beat + 5
    if ($script:Cfg.Test) { $need = $script:Cfg.Beat + 1 }
    if (-not (Test-TimeLeft $need)) { return 'wait' }
    Wait-Seconds $need
    $a = Read-Lock
    $script:Seen = $a
    if (-not $a.Exists) { return 'retry' }
    if ($a.Id -ceq $L.Id -and $a.MtimeTicks -eq $L.MtimeTicks -and (Reset-Lock $a $false)) { return 'retry' }
    return 'wait'
}

# Looks at the lock file once. 'retry': try to take it at once; 'wait': it is
# held (by $script:Seen).
function Step-Lock {
    $l = Read-Lock
    $script:Seen = $l
    if (-not $l.Exists) { return 'retry' }
    $stale = $script:Cfg.Stale
    $age = (ConvertTo-Epoch ([DateTime]::UtcNow)) - $l.MtimeEpoch
    if ($age -lt (0 - $stale)) {
        # The clock went back: count the stale time from here.
        try { [IO.File]::SetLastWriteTimeUtc($script:LockPath, [DateTime]::UtcNow) } catch { Write-Msg ("could not reset the time of the lock file: " + $_.Exception.Message) }
        return 'wait'
    }
    if (-not $l.Valid -and $l.Size -eq 0) {
        [void](Reset-Lock $l $true)
        return 'retry'
    }
    if ($age -le $stale) { return 'wait' }
    # The pid is only known for files of this port (shell=powershell); the pid
    # of a Git Bash owner is an MSYS pid that cannot be seen from here.
    if ($l.Valid -and $l.Host -ieq $script:HostName -and $l.Shell -ceq 'powershell' -and -not (Test-OwnerAlive $l)) {
        if (Reset-Lock $l $false) { return 'retry' }
        return 'wait'
    }
    return (Confirm-Reset $l)
}

function Invoke-Acquire([string]$Token, [string]$Branch, [string]$Label) {
    $spin = 0
    $script:Begin = [DateTime]::UtcNow
    Remove-OldScratch
    while ($true) {
        $script:State.MaybeHeld = $true
        if (Publish-LockFile $Token $Branch $Label) { return }
        if ((Step-Lock) -eq 'retry') {
            $spin++
            if ($spin -gt 5) { Start-Sleep -Milliseconds 100 }
            continue
        }
        $spin = 0
        $l = $script:Seen
        $elapsed = ([DateTime]::UtcNow - $script:Begin).TotalSeconds
        if ($null -ne $script:MaxWait -and $elapsed -ge $script:MaxWait) {
            Stop-Script 75 ("gave up after " + [int][Math]::Floor($elapsed) + "s waiting for " + $l.Branch + " (" + $l.Command + ")")
        }
        $w = [double](Get-RandomInt $script:Cfg.Min $script:Cfg.Max)
        if ($null -ne $script:MaxWait -and $w -gt ($script:MaxWait - $elapsed)) { $w = $script:MaxWait - $elapsed }
        $since = $l.MtimeEpoch
        if ($l.StartedEpoch -ge 0) { $since = $l.StartedEpoch }
        $held = [Math]::Max(0, (ConvertTo-Epoch ([DateTime]::UtcNow)) - $since)
        Write-Msg ("waiting for " + $l.Branch + " (" + $l.Command + "), held for " + $held + "s; trying again in " + [int][Math]::Ceiling($w) + "s")
        Wait-Seconds $w
    }
}

# Returns why the lock is lost, or '' when it is ours and touched.
function Update-Heartbeat([string]$Token) {
    # Read-Lock says "not there" also after sharing errors: look twice.
    if ((Read-Lock).Token -cne $Token) {
        Start-Sleep -Seconds 1
        if ((Read-Lock).Token -cne $Token) { return 'the lock file is gone or belongs to another run' }
    }
    try {
        [IO.File]::SetLastWriteTimeUtc($script:LockPath, [DateTime]::UtcNow)
    } catch [IO.FileNotFoundException] {
        return 'the lock file is gone'
    } catch {
        Write-Msg ("could not update the lock file: " + $_.Exception.Message)
    }
    return ''
}

function Release-Lock([string]$Token) {
    try {
        # A reaper may hold the claim for a moment, until it sees that the file is fresh.
        for ($i = 0; $i -lt 25 -and (Read-Lock).Token -ceq $Token; $i++) {
            if (Remove-LockOf $Token $null) { return }
            Start-Sleep -Milliseconds 200
        }
        if ((Read-Lock).Token -ceq $Token) { Write-Msg ("could not remove " + $script:LockPath + "; it counts as stale in " + $script:Cfg.Stale + "s") }
    } catch {
        Write-Msg ("could not give back the lock: " + $_.Exception.Message)
    }
}

# Two nested Job Objects, both kill-on-close. A holds the wrapper, so every
# process it starts joins A at creation, race-free; when the wrapper dies in any
# way the handle closes and the whole tree goes (this replaces the process group
# and the watchdog of the shell version). A cannot stop the job on purpose (it
# would kill the wrapper too), so the child is also put in B, which the wrapper
# may terminate. A grandchild made before the child is in B stays only in A and
# ends with the wrapper. Nested jobs need Windows 8 or later.
function Initialize-JobObjects($Ctx) {
    if (-not $script:IsWin) { return }
    try {
        if (-not ('HeavyLockJob' -as [type])) { Add-Type -TypeDefinition $script:JobSource }
        $a = [HeavyLockJob]::Create()
        $me = [Diagnostics.Process]::GetCurrentProcess().Handle.ToInt64()
        # A is never closed on purpose: closing it is the kill.
        if ($a -eq 0 -or -not [HeavyLockJob]::Assign($a, $me)) {
            Write-Msg 'could not put the wrapper in a job object: children may outlive it'
        }
        $Ctx.JobB = [HeavyLockJob]::Create()
    } catch {
        Write-Msg ("no job object, children may outlive the wrapper: " + $_.Exception.Message)
    }
}

# Priority and affinity are inherited, so setting them on the wrapper before the
# child starts leaves no gap. Failures do not matter for the lock.
function Set-OwnLimits([int]$Cores) {
    try {
        $me = [Diagnostics.Process]::GetCurrentProcess()
        $me.PriorityClass = [Diagnostics.ProcessPriorityClass]::BelowNormal
        $mask = $me.ProcessorAffinity.ToInt64()
        $new = [long]0
        $used = 0
        for ($i = 0; $i -lt 63 -and $used -lt $Cores; $i++) {
            $bit = [long]1 -shl $i
            if (($mask -band $bit) -ne 0) {
                $new = $new -bor $bit
                $used++
            }
        }
        if ($new -ne 0) { $me.ProcessorAffinity = New-Object IntPtr ($new) }
    } catch {
        Write-Msg ("could not lower the priority or pin the cores: " + $_.Exception.Message)
    }
}

function Set-ChildEnv($Psi, [int]$N, [string]$Token) {
    $e = $Psi.EnvironmentVariables
    $e.Remove('NIGHTAGENT_LOCK_COMMAND')
    foreach ($k in 'GOMAXPROCS', 'JOBS', 'VITEST_MAX_WORKERS') {
        $cur = $e[$k]
        $smaller = ($null -ne $cur -and $cur -match '^[0-9]{1,6}$' -and [int]$cur -ge 1 -and [int]$cur -lt $N)
        if (-not $smaller) { $e[$k] = [string]$N }
    }
    foreach ($k in 'NIGHTAGENT_JOBS', 'RAYON_NUM_THREADS', 'ROLLDOWN_WORKER_THREADS') { $e[$k] = [string]$N }
    $e['NIGHTAGENT_LOCK_HELD'] = $Token
}

function Stop-Workload($Ctx) {
    if ($Ctx.Stopped) { return }
    $Ctx.Stopped = $true
    try {
        if ($Ctx.JobB -ne 0) {
            [HeavyLockJob]::Kill([long]$Ctx.JobB)
            [HeavyLockJob]::Close([long]$Ctx.JobB)
            $Ctx.JobB = 0
        }
        if ($null -ne $Ctx.Proc -and -not $Ctx.Proc.HasExited) { $Ctx.Proc.Kill() }
    } catch {
        # The job may have ended between the check and the kill.
        if ($null -ne $Ctx.Proc -and -not $Ctx.Proc.HasExited) { Write-Msg ("could not stop the job: " + $_.Exception.Message) }
    }
}

function Start-Child($Psi, [string]$Path) {
    try {
        return [Diagnostics.Process]::Start($Psi)
    } catch [ComponentModel.Win32Exception] {
        Stop-Script 126 ("cannot run " + (Remove-Control $Path) + ": " + $_.Exception.Message)
    }
}

function Invoke-Workload([string]$Path, [string[]]$CmdArgs, [string]$Token, [int]$Cap) {
    $ctx = @{ Proc = $null; JobB = [long]0; Stopped = $false }
    try {
        $psi = New-StartInfo $Path $CmdArgs
        Set-ChildEnv $psi $Cap $Token
        Set-OwnLimits $Cap
        Initialize-JobObjects $ctx
        $proc = Start-Child $psi $Path
        $ctx.Proc = $proc
        if ($ctx.JobB -ne 0 -and -not [HeavyLockJob]::Assign([long]$ctx.JobB, $proc.Handle.ToInt64())) {
            [HeavyLockJob]::Close([long]$ctx.JobB)
            $ctx.JobB = 0
        }
        $nextBeat = [DateTime]::UtcNow.AddSeconds($script:Cfg.Beat)
        while (-not $proc.WaitForExit(500)) {
            if ([DateTime]::UtcNow -ge $nextBeat) {
                $why = Update-Heartbeat $Token
                if ($why -ne '') {
                    $script:State.Lost = $true
                    Write-Msg ("lock lost: " + $why + "; stopping the job")
                    Stop-Workload $ctx
                    $script:ExitCode = 76
                    return
                }
                $nextBeat = [DateTime]::UtcNow.AddSeconds($script:Cfg.Beat)
            }
        }
        $proc.WaitForExit()
        $script:ExitCode = $proc.ExitCode
        # Whatever the job left running ends before the lock is given back.
        Stop-Workload $ctx
    } finally {
        if ($null -ne $ctx.Proc) {
            # Ctrl+C reaches the job from the console too: give it the grace time.
            if (-not $ctx.Stopped) { [void]$ctx.Proc.WaitForExit($script:Cfg.Grace * 1000) }
            Stop-Workload $ctx
        }
    }
}

# Used for DISABLE=1 and nested calls: no lock, no limits, no job.
function Invoke-Direct([string]$Path, [string[]]$CmdArgs) {
    $p = Start-Child (New-StartInfo $Path $CmdArgs) $Path
    try {
        while (-not $p.WaitForExit(500)) { }
        $script:ExitCode = $p.ExitCode
    } finally {
        if (-not $p.HasExited) { $p.Kill() }
    }
}

function Show-Usage {
    [Console]::Out.WriteLine('usage: heavy-lock.ps1 [--] COMMAND [ARG...] | -Reap | --reap | -Status | --status | -h')
    [Console]::Out.WriteLine('environment: NIGHTAGENT_LOCK_DISABLE=1, _DIR, _MAX_WAIT, _COMMAND and NIGHTAGENT_JOBS, as in heavy-lock.sh')
}

function Invoke-Main([string[]]$Argv) {
    $a = @($Argv)
    $mode = 'run'
    if ($a.Count -gt 0) {
        $f = [string]$a[0]
        if ($f -match '^(-h|-help|--help)$') {
            Show-Usage
            return
        } elseif ($f -match '^--?reap$') {
            $mode = 'reap'
        } elseif ($f -match '^--?status$') {
            $mode = 'status'
        } elseif ($f -ceq '--') {
            $a = @($a | Select-Object -Skip 1)
        } elseif ($f.StartsWith('-')) {
            Stop-Script 64 ("unknown option: " + (Remove-Control $f))
        }
    }
    if ($mode -ne 'run' -and $a.Count -gt 1) { Stop-Script 64 'no other arguments after --reap and --status' }
    if ($mode -eq 'run') {
        if ($a.Count -eq 0) { Stop-Script 64 'no command given (see --help)' }
        $rest = @($a | Select-Object -Skip 1)
        $disable = $env:NIGHTAGENT_LOCK_DISABLE
        if ($disable -ceq '1') {
            Invoke-Direct (Resolve-Command $a[0]) $rest
            return
        }
        if ($disable) { Write-Msg ("NIGHTAGENT_LOCK_DISABLE=" + (Limit-Text $disable) + " does not disable the lock; only 1 does") }
    }

    $script:Cfg = Get-LockConfig
    Set-LockDir
    if ($mode -eq 'status') {
        $l = Read-Lock
        if (-not $l.Exists -or $l.Size -eq 0) { $l.Lines = @('free') }
        foreach ($line in $l.Lines) { [Console]::Out.WriteLine($line) }
        return
    }
    if ($mode -eq 'reap') {
        [void](Step-Lock)
        return
    }

    $script:MaxWait = ConvertFrom-MaxWait
    $cap = Get-JobCap
    $exe = Resolve-Command $a[0]
    $held = $env:NIGHTAGENT_LOCK_HELD
    if ($held -cmatch '^[0-9a-f]{16,64}$' -and (Read-Lock).Token -ceq $held) {
        Invoke-Direct $exe $rest
        return
    }

    Initialize-LockDir
    $label = $env:NIGHTAGENT_LOCK_COMMAND
    if (-not $label) { $label = ($a -join ' ') }
    $branch = Get-BranchName
    $token = New-Token
    try {
        Invoke-Acquire $token $branch $label
        Invoke-Workload $exe $rest $token $cap
    } finally {
        if ($script:State.MaybeHeld -and -not $script:State.Lost) { Release-Lock $token }
    }
}

# Dot-sourced by the tests: the functions are all they want.
if ($MyInvocation.InvocationName -eq '.') { return }

$script:CmdArgs = @($args)
try {
    Invoke-Main $script:CmdArgs
} catch {
    $msg = $_.Exception.Message
    if ($msg -cmatch '^heavy-lock-exit:([0-9]+)$') {
        $script:ExitCode = [int]$Matches[1]
    } else {
        Write-Msg ("error: " + $msg)
        $script:ExitCode = 70
    }
}
exit $script:ExitCode
