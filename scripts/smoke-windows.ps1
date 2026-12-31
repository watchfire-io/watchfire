# Starts, asks and stops a daemon through the command line, as a user would.
# Run by CI with watchfire on PATH and USERPROFILE set to an empty folder.
$ErrorActionPreference = "Stop"

function Expect($what, $pattern, $output) {
    Write-Host $output
    if ("$output" -notmatch $pattern) { throw "$what`: expected '$pattern'" }
}

Expect "before the start" "not running" (watchfire daemon status | Out-String)
# To a file: the daemon must not hold on to this script's output.
watchfire daemon start > start.txt
Expect "start" "started \(PID" (Get-Content start.txt | Out-String)
Expect "status" "Daemon is running" (watchfire daemon status | Out-String)
Expect "second start" "already running" (watchfire daemon start | Out-String)
Expect "stop" "Daemon stopped" (watchfire daemon stop | Out-String)
if (Get-Process watchfired -ErrorAction SilentlyContinue) { throw "a daemon is still there" }

# Started the way the app does: without a console.
$node = "require('child_process').spawn('watchfired.exe', [], { detached: true, stdio: 'ignore' }).unref()"
node -e $node
foreach ($i in 1..50) {
    Start-Sleep -Milliseconds 200
    $status = watchfire daemon status | Out-String
    if ($status -match "is running") { break }
}
Expect "status after a start by the app" "Daemon is running" $status
Expect "stop" "Daemon stopped" (watchfire daemon stop | Out-String)
