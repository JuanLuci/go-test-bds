#!/usr/bin/env bash
# Tests an add-on in an environment of its own and exits with the result.
#
#   bash <this folder>/run.sh --pack <add-on>
#
# Run it from a clone of go-test-bds that has been built. It takes the flags of
# `gotestbds env up`. The logs stay in logs/ next to this file, and with --viewer
# the screenshots in pictures/.
set -euo pipefail

tests=$(cd "$(dirname "$0")" && pwd)
name=test-$$

# The tests import from this clone. An editor reads the file too. `pwd -W` gives a
# path that Windows programs understand.
clone=$(pwd -W 2>/dev/null || pwd)
cat >"$tests/tsconfig.json" <<EOF
{
  "extends": "$clone/tsconfig.json",
  "compilerOptions": {
    "incremental": false,
    "tsBuildInfoFile": null,
    "noUnusedLocals": false,
    "types": [],
    "paths": {
      "go-test-bds": ["$clone/scripts/index.ts"],
      "@minecraft/*": ["$clone/node_modules/@minecraft/*"]
    }
  },
  "include": ["**/*.ts"]
}
EOF

# The bundler does not look at types: without this, a forgotten import only fails
# in the game.
npx tsc -p "$tests/tsconfig.json"
npx esbuild "$tests/main.ts" --bundle --format=esm --target=es2021 \
  --external:@minecraft/server --external:@minecraft/server-ui \
  --outfile="$tests/scripts/main.js" --log-level=warning

info=$(bin/gotestbds env up --name "$name" --pack "$tests" "$@")
log=$(node -p 'JSON.parse(fs.readFileSync(0)).logs.bds' <<<"$info")
pictures=$(node -p 'JSON.parse(fs.readFileSync(0)).artifacts ?? ""' <<<"$info")
finish() {
  rm -rf "$tests/logs" "$tests/pictures"
  cp -r "$(dirname "$log")" "$tests/logs"
  if [ -d "$pictures" ]; then cp -r "$pictures" "$tests/pictures"; fi
  bin/gotestbds env down --name "$name"
}
trap finish EXIT

bin/gotestbds env exec --name "$name" "scriptevent mytests:run" >/dev/null
for ((i = 0; i < 300; i++)); do
  if grep -qE '"kind":"runEnd"|\[tests\] aborted' "$log"; then break; fi
  sleep 1
done

# What the tests said, and every error the server logged.
grep -E '\[tests\]| ERROR\]' "$log" || true
if ! grep -q '"kind":"runEnd"' "$log"; then
  echo "the run did not finish, see $tests/logs" >&2
  exit 1
fi
grep '"kind":"runEnd"' "$log" | grep -q '"failed":0,'
