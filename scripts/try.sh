#!/bin/bash
# Try this checkout without touching the Watchfire you use: its own home
# folder, daemon and demo project, and a pretend agent that needs no account.
#
#   scripts/try.sh      then follow what it prints; "exit" stops everything
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
echo "Building..." # without the telemetry key, so a trial run reports nothing
make -C "$repo" build POSTHOG_KEY= >/dev/null 2>&1 || { echo "The build failed: run 'make build' to see why."; exit 1; }

home=$(cd "$(mktemp -d /tmp/watchfire-try.XXXXXX)" && pwd -P)
export HOME=$home PATH="$home/bin:$repo/build:$PATH"
export GIT_AUTHOR_NAME=Try GIT_AUTHOR_EMAIL=try@example.com GIT_COMMITTER_NAME=Try GIT_COMMITTER_EMAIL=try@example.com
demo=$home/demo
mkdir -p "$home/bin" "$home/.watchfire" "$demo/.watchfire/tasks"

cat > "$home/bin/pretend-agent" <<'A'
#!/bin/bash
n=$(basename "$PWD"); task="$WATCHFIRE_PROJECT_ROOT/.watchfire/tasks/$n.yaml"
[ -f "$task" ] || { echo "Pretend agent: I only do the demo tasks."; exec sleep 600; }
echo "Pretend agent: working on task $n..."; sleep 4
case $n in
  0001) echo "made by task $n" > "file-$n.txt"
        case "$*" in
          *"repair it"*) echo "The check failed. Repairing it."; printf 'echo "4 tests passed"\n' > test.sh ;;
          *) printf 'echo "sum(2,2) = 5, want 4"; exit 1\n' > test.sh ;;
        esac ;;
  0002) printf 'echo "always broken"; exit 1\n' > test.sh ;;
  *) echo "made by task $n" > "file-$n.txt" ;;
esac
git add -A; git commit -qm "task $n"
sed 's/^status: ready/status: done/' "$task" > "$task.new" && echo "success: true" >> "$task.new" && mv "$task.new" "$task"
echo "Done."; exec sleep 600
A
cat > "$home/bin/watchfire-app" <<A
#!/bin/bash
# Its own data folder, or it would only bring your installed app to the front.
cd "$repo/gui" && exec npx electron-vite dev -- --user-data-dir="$home/app"
A
chmod +x "$home/bin/"*

printf 'version: 1\nagents:\n  claude-code:\n    path: %s\ndefaults:\n  default_agent: claude-code\n  default_sandbox: none\n  auto_merge: true\n  auto_delete_branch: true\n' "$home/bin/pretend-agent" > "$home/.watchfire/settings.yaml"
printf 'version: 1\nprojects:\n  - project_id: try-demo\n    name: demo\n    path: %s\n    position: 1\n' "$demo" > "$home/.watchfire/projects.yaml"
printf 'version: 1\nproject_id: try-demo\nname: demo\nstatus: active\ndefault_agent: claude-code\nsandbox: auto\nauto_merge: true\nauto_delete_branch: true\nauto_start_tasks: true\nnext_task_number: 5\nrun_command: sh serve.sh\n' > "$demo/.watchfire/project.yaml"
task() { printf "version: 1\ntask_id: trydemo$1\ntask_number: $1\ntitle: '$2'\nprompt: Pretend work.\nstatus: ready\nposition: $1\n${3:-}" > "$demo/.watchfire/tasks/000$1.yaml"; }
task 1 'Fails once, then gets repaired'
task 2 'Never passes'
task 3 'Passes at once'
task 4 'Waits for task 2' 'depends_on: [2]\n'
cd "$demo"
git init -qb main; echo '.watchfire/' > .gitignore; printf 'test:\n\t@sh test.sh\n' > Makefile; echo 'echo "4 tests passed"' > test.sh
echo 'echo "Demo app on http://localhost:$PORT"; exec python3 -m http.server "$PORT" --bind 127.0.0.1' > serve.sh
git add -A; git commit -qm "Demo project"

watchfired > "$home/daemon.log" 2>&1 & daemon=$!
trap 'watchfire daemon stop >/dev/null 2>&1 || kill $daemon 2>/dev/null || true; echo "Stopped. Files are in $home"' EXIT
for _ in $(seq 100); do grep -qs "pid: $daemon" "$home/.watchfire/daemon.yaml" && break; sleep 0.2; done
grep -qs "pid: $daemon" "$home/.watchfire/daemon.yaml" || { echo "The daemon did not start:"; tail "$home/daemon.log"; exit 1; }

cat <<'T'

You are in a demo project with 4 tasks. Your own Watchfire is not involved.

  watchfire checks suggest --apply   use "make test" as the check
  watchfire run all                  run the tasks (under a minute)
  watchfire task list                1 and 3 merged, 2 waits for you, 4 waits for 2
  watchfire checks result 1          how a task did
  watchfire inbox                    what waits for you
  watchfire review 1 --diff          a task's work, and what to do with it
  watchfire review run 1             the demo app on that work
  git --no-pager log --oneline       what reached main
  watchfire                          the terminal interface (v opens the Inbox)
  watchfire-app                      the app
  exit                               stop everything

T
export BASH_SILENCE_DEPRECATION_WARNING=1
printf 'PS1="watchfire-try\\$ "\n' > "$home/.tryrc"
bash --rcfile "$home/.tryrc" || true
