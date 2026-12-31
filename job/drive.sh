#!/usr/bin/env bash
# drive.sh <work folder>: work/tests, work/addon, work/args, work/times
# Repeats the test folder's run.sh in up to three lanes, a server each.
w=$1; mkdir -p "$w/out"
times=$(cat "$w/times"); mapfile -t args < "$w/args"
if [ -f "$w/fetch.sh" ]; then (cd "$w" && bash fetch.sh) || exit 1; fi
bin/gotestbds env up --name warm >/dev/null 2>&1; bin/gotestbds env down --name warm >/dev/null 2>&1
one() {
  local n=$1; local t="$w/lane$n"; cp -r "$w/tests" "$t"
  # The folder may be called anything in the guide; the script uses its own path.
  local start=$SECONDS
  timeout -k 20 480 bash "$t/run.sh" --pack "$w/addon" "${args[@]}" > "$w/out/run$n.txt" 2>&1
  echo "exit $? after $((SECONDS-start))s" >> "$w/out/run$n.txt"
  if [ -d "$t/logs" ]; then mkdir -p "$w/out/logs$n"; for f in "$t"/logs/*; do tail -c 400000 "$f" > "$w/out/logs$n/$(basename "$f")"; done; fi
}
for ((i = 1; i <= times; i++)); do
  while [ "$(jobs -rp | wc -l)" -ge 3 ]; do wait -n; done
  one "$i" & sleep 4
done
wait
bin/gotestbds env list > "$w/out/left.txt" 2>&1
