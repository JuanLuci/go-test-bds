# AGENTS.md

## Test an add-on in ten minutes

For anyone with a pack or a `.mcaddon` who has never used this project. You need
Git, [Go](https://go.dev/dl/) 1.26 and Node.js 22 or newer, on Linux or Windows. On
Windows, use Git Bash. You need neither Minecraft nor an account.

**1. Install.**

```bash
git clone -b dev https://github.com/JuanLuci/go-test-bds.git
cd go-test-bds
npm ci
go build -o "bin/gotestbds$(go env GOEXE)" .
```

`npm ci` may warn that the install script of `esbuild` was not run. It works without it.

**2. Start an environment:** a real server with a new world, the packs and a bot
called `TestBot` that has joined. The first start also downloads the server from
Mojang, under the [Minecraft EULA](https://www.minecraft.net/eula). It takes about
330 MB in `~/.cache/gotestbds`, or `%LocalAppData%\gotestbds` on Windows.

```bash
bin/gotestbds env up --name try --pack testdata/example-pack
bin/gotestbds env exec --name try "execute as TestBot at @s run setblock ~ ~3 ~ example:chest"
bin/gotestbds env down --name try
```

`exec` prints what the server answered. An environment runs until `down`, so always
end with it; `env list` shows what is left.

**3. Run a first test.** [`testdata/first-test`](testdata/first-test) is a test pack to
copy. `run.sh` starts an environment, runs the tests, prints the result and stops it. It
takes the same flags as `env up`.

```bash
cp -r testdata/first-test ../my-tests
bash ../my-tests/run.sh --pack testdata/example-pack
```

This takes about 15 seconds on Linux and 30 on Windows. A longer suite may take minutes,
and `run.sh` gives up after five: if your commands are cut off sooner, run it in the
background.

Now make it yours: give the path of your add-on instead of `testdata/example-pack` (a
pack folder, a folder of packs, or a `.mcpack`, `.mcaddon` or `.zip` file), and put two
new UUIDs in `manifest.json`. In `main.ts`, change the names at the top, drop the tests
that do not fit and write your own next to them:

- **Act with the bot, then ask the server.** `main.ts` shows both: `use` clicks a block,
  `runAction` moves items, and `itemsOf` reads what the server has in a block or a
  player.
- **`ctx.bot` has a method for most things a player does.** Each is described in
  [`bot.ts`](scripts/bot.ts). `runAction(bot.player, name, parameters)` reaches the
  rest; the names and parameters are in
  [`types.ts`](scripts/__generated__/types.ts).
- **Wait for a state, not for a time.** `assertEventually` fails the test when the state
  never comes. `waitFor`, `sleep`, `seconds`, `ticks` and every `assert` function also
  come from `go-test-bds`; [`index.ts`](scripts/index.ts) lists all of it.
- **For a machine, or leaving and rejoining,** copy from
  [`exampleSuite.ts`](scripts/e2e/exampleSuite.ts). It imports from `"../index"`, which
  has to become `"go-test-bds"`.

**4. Read a failure.** `run.sh` prints what the tests said and every error the server
logged, and exits with 1 if a test failed or the run never finished:

```
[... ERROR] [Scripting] [go-test-bds example add-on] Unhandled promise rejection: TypeError: cannot read property 'here' of undefined at welcome (main.js:24:17)
[... WARN] [Scripting] [tests]   FAIL using the block opens its form (15250ms) — action "waitForForm" timeout: timed out waiting for form: context deadline exceeded
```

- Start with the first `ERROR`. Here the add-on threw, and the test only saw that no
  form came.
- A failed test without an `ERROR` is about behaviour, for example
  `form title: expected "Another title" but got "Example add-on"`.
- `error TS...` comes before anything starts: the tests do not compile.
- `{"error": ...}` means that the environment did not start. It names a bad pack, or
  quotes the ends of the logs.
- The whole story is in `logs/` next to `run.sh`: `bds.log` is the server's side,
  `bot.log` the bot's.

**5. Run it in GitHub Actions.** With the tests in `my-tests/` and the add-on in
`my_addon/` of your repository, save this as `.github/workflows/addon.yml`:

```yaml
name: Test add-on
on: push
jobs:
  test:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v4
      - run: |
          git clone -b dev https://github.com/JuanLuci/go-test-bds.git "$RUNNER_TEMP/go-test-bds"
          cd "$RUNNER_TEMP/go-test-bds"
          npm ci
          go build -o bin/gotestbds .
          bash "$GITHUB_WORKSPACE/my-tests/run.sh" --pack "$GITHUB_WORKSPACE/my_addon"
      - uses: actions/upload-artifact@v4
        if: failure()
        with:
          name: logs
          path: my-tests/logs
```

**6. Let an agent play.** `gotestbds mcp` gives Claude Code, or any other MCP client,
the environments and the bot as tools:

```bash
claude mcp add gotestbds -- "$PWD/bin/gotestbds" mcp
```

On Windows, write the whole path instead, from `C:\` to `gotestbds.exe`.

An order that works, here with the example add-on:

1. `start_environment` with the paths of the packs, then `read_log`: errors from
   loading them are there.
2. `run_command`, one at a time: `tp TestBot 0.5 200 0.5`,
   `fill -4 199 -4 4 199 4 stone`, `tp TestBot 0.5 200 0.5` and
   `setblock 2 200 0 example:chest`. This gives the bot flat ground in any world.
3. `look_at_block` until it returns the new block, then `use_block`. It returns the
   form or container that opened.
4. `answer_form`, `move_items` and `get_inventory`. `place_block` places what the bot
   holds, so `give` it the block first. `bot_action` does the rest, such as
   `closeContainer`, which has to come before the next `use_block`.
5. Ask the server what happened: `run_command` with `testforblock 2 200 0 example:chest`
   or `testfor @a[hasitem={item=diamond,quantity=2}]`, and `read_log` from the last
   cursor on.
6. `stop_environment`.

**7. Take pictures, if they matter.** Build the viewer once. It draws in a browser, so
each one takes about 1 GB of memory and keeps the processor busy. The first start also
downloads the vanilla textures.

```bash
cd viewer
npm ci && npx playwright install chromium
npm run build && npm run build:capture
cd ..
bash ../my-tests/run.sh --pack testdata/example-pack --viewer
```

`ctx.screenshot("name")` in a test then leaves a picture under `pictures/` next to
`run.sh`, in a folder for the run and the test. The camera is behind the bot, which
hides what it looks at: look past the block first.

Over MCP, give `start_environment` `viewer: true`. `screenshot` returns the path of a
file that goes with the environment, so look at it before you stop.

### What trips people up

The numbers are [issues](https://github.com/JuanLuci/go-test-bds/issues). Remove a line
when its issue is closed.

- **Success is not proof.** It means that the bot did its part. `interactWithBlock`
  succeeds when nothing opened (#30), and `dropSelectedItem` before the server has
  answered (#25). Assert on the server's side as well.
- **Packs are copied at the start.** After a change, stop the environment and start it
  again (#21). `run.sh` always starts a new one.
- **Every world is new and random.** Build your own ground, or fix the world with
  `--property level-seed=1`. A chest with a solid block on top does not open.
- **Scripts answer later than commands.** The output of `scriptevent` is in the log
  after the returned cursor. There is no tool for waiting yet (#50): `get_form` with
  `waitMs` waits for a form, and for the rest read the log again.
- **Moving items inside the inventory needs an open container** (#24). A single chest
  is reported with 54 slots, but only 27 exist (#28).
- **A lost bot does not come back.** `botStatus` in `env list` and
  `list_environments` is `online`, `connecting` or `lost`. When it is `lost`, stop the
  environment and start a new one. A bot that dies respawns after three seconds.
- **`runAction` and the control API ignore parameters they do not know** (#52):
  `position` instead of `pos` means the block at 0, 0, 0. `bot_action` refuses them.
- **An environment has one bot** (#20), so nothing between two players can be tested.
- **Bundle the SDK from the clone that built the bot,** as `run.sh` does. The npm
  package of the original project does not have the changes of this fork.

### What a green run does not prove

- **How it looks.** Nothing here is the real client, and the viewer only approximates
  it. Check models, textures, animations, particles and menus in the game.
- **How it plays.** Touch and controller input, sound and frame rate are not tested.
- **That it works in a normal world.** Environments turn on Beta APIs and other
  experiments, so an add-on that needs one without saying so passes here. They are also
  creative and peaceful, unless you add `--property gamemode=survival`.
- **That it works in another version.** One pinned server version is tested, unless you
  add `--bds-version latest`.

## Learned User Preferences

- This repo is an **SDK for everyone**, not a single-addon helper library. Anything
  another addon would plausibly want — a bot action, a wait primitive, an
  assertion, a reporter — belongs here, not in the consuming repo. Only
  project-specific fixtures stay downstream.
- Commit straight to `main` here; consumers get changes via
  `npm i github:smell-of-curry/go-test-bds`.
- Judge a capture by decoding it, not by the run reporting green: pull evenly
  spaced frames out of the webm and read the burnt-in overlay, then say plainly
  what the recording is worth. Every real bug in the viewer path — an empty
  world after a teleport, columns stuck `partial`, a recording covering ten
  seconds of a minute-long run — was found that way and was invisible otherwise.

## Learned Workspace Facts

- The bot's world copy took three fixes to become trustworthy against current
  BDS, all of which showed up as `unknown sub chunk version 89` and a bot that
  could not see a block the server had just placed: `LevelChunk.SubChunkCount`
  is a **request-mode sentinel** (limited/limitless), not a count, so the raw
  payload holds biomes rather than sub-chunks and the sub-chunks must be
  requested (in sub-chunk units, `0..count-1`, capped at `HighestSubChunk+1`);
  with `block-network-ids-are-hashes` (the BDS default, mirrored on `World` as
  `hashedIDs`) palette entries are **FNV hashes**, decoded through
  `blockRegistry.HashToRuntimeID`; and server-side edits arrive as
  `UpdateSubChunkBlocks`, which used to be unhandled. Undecodable blocks are
  deliberately **solid** (`world.UnknownBlock`): read as air, a floor of custom
  blocks is one the bot falls through, and it never lands because everything
  below is air too.
- Custom blocks are named from `GameData.CustomBlocks`, whose traits arrive as a
  list (`{name, enabled_states: {cardinal_direction: 1b}}`) that never says what
  values a state has; `wire.blockTraits` supplies them. With
  `block-network-ids-are-hashes=false` an ID is an index into **vanilla and
  custom permutations together**, sorted by the FNV-1 hash of the block name, so
  every custom block moves the vanilla ones after it (`world.blockPalette`). BDS
  also lists its own data-driven blocks there (`minecraft:snow_bricks`), which
  must not count twice. After a Bedrock update, run the "Custom blocks (BDS)"
  workflow and copy the capture it prints into `testdata/custom-blocks-capture`.
- Item network IDs are the server's own numbering, so an ID means another item in
  dragonfly's table. `internal.ItemNames` turns the list from the join sequence into
  names, and every inventory and entity decodes its items with it. An item that only
  the server knows becomes an `AddonItem`: it has a name, but is no tool, food or
  block.
- BDS counts the mining itself: from `StartBreak` it goes on at that place, breaks the
  block when it is due, and then the next block that appears there, until
  `AbortBreak`. So every break ends with one. With a tool whose speed the bot does not
  know, the block is gone before the bot expects it.
- A click hits the outline of a block, which is not what the block collides with: a
  plant, a lever or a sign has an outline and no collision. `world.Outline` has it, from
  `gotestbds/world/outlines.json`. After a Bedrock update, make that file again: run
  `gotestbds env up --name outlines --pack testdata/outlines-pack`, then
  `gotestbds env exec --name outlines "scriptevent outlines:run 0"`, and give the
  `bds.log` to `go run ./cmd/outlines`. It takes ten minutes. Some blocks crash the
  server; go on in a new environment after the last `INDEX` in the log, and pass the
  logs together.
- `StartJumping` and `SneakDown` in `PlayerAuthInput` move the player. Scripts hear of
  the buttons (`playerButtonInput`, `inputInfo`) only through the `...Raw` flags.
- A sub-chunk request answered `SubChunkResultSuccessAllAir` carries **no
  payload**, so a decode loop that skips every non-`Success` entry never retires
  it, the column's pending count never reaches zero, and every column with sky
  above it stays `partial` forever. Call `ReceiveSubChunk()` for it and leave
  only genuine failures (`ChunkNotFound`, index out of bounds) pending. Bedrock
  also never sends light — the client computes it, and dragonfly already
  implements the propagation — so anything that needs light fills it locally
  instead of reading it off the wire.
- **BDS sends Script API inventory writes as `InventoryTransaction`.** For
  `Container.setItem`, `addItem`, `swapItems` and the like there is no
  `InventorySlot`. A client that ignores the packet keeps the old item, and BDS
  drops its next click without an error. `EntityEquippable.setEquipment` comes as
  `InventorySlot`, and `/give` and `/replaceitem` as the whole inventory.
- A custom block with a `minecraft:block_entity` container opens as container
  type 37, not as a chest, and takes `ContainerLevelEntity` in stack requests.
  BDS pushes Script API writes to its container to a client that has it open.
- BDS identifies an offline client by `ClientData.SelfSignedID`, not by its
  identity UUID. `main.go` derives it from the bot's name; left empty, the dialer
  picks a random one and every connection is a new player without its tags and
  inventory.
- `StartGame` gives a player new to BDS a height near y=32768. The real one comes
  in `Respawn` with state `ReadyToSpawn`, before the spawn. Both packets give the
  eyes, 1.62 above the feet that `Actor.Position` means.
- A `MovePlayer` handler is what applies server-side teleports (`Player.teleport`,
  `/tp`, portals). Physics is also frozen while the bot's own chunk is missing —
  simulating against an absent world reads it as air and walks the bot out
  through the bottom in the second before its first chunk arrives. Moving the
  actor is not enough on a teleport: `unloadChunks` prunes against
  `loadingCenter` rather than the actor position, so destination columns are
  discarded as they arrive unless the handler also calls `SetChunkLoadCenter`,
  and the server keeps streaming around the old position until the bot
  acknowledges with a `PlayerAuthInput` at the destination (`SendMovement()`)
  instead of waiting for the next tick. `NetworkChunkPublisherUpdate.Radius` is
  in **blocks** (`chunkRadius << 4`), so it decodes with `>> 4` — shifting it the
  other way turns an 8-chunk view into 2048 and disables pruning entirely.
- BDS simulates every player from `PlayerAuthInput` and pulls it a little towards
  what the client says, or sends `CorrectPlayerMovePrediction` when the two are more
  than `player-position-acceptance-threshold` apart. A bot that computes a tick
  differently is therefore not where a player would be, and nothing is logged.
  `physics.Computer` has the server's order: input, move, then gravity and friction.
  Motion and corrections are about a tick that is over, so `Actor.Push` and
  `Actor.Correct` go back to it and repeat the ticks since. To check a change, start
  an environment with `--property server-authoritative-movement-strict=true`: the
  server then goes its own way, and corrects every tick that differs.
- Custom `UnmarshalJSON` must never unmarshal into its own receiver: `Pos` did,
  which recursed until the stack overflowed and killed the bot on the first
  instruction carrying a position (`getBlock`). Decode through a plain
  array/struct instead.
- Reporter output goes out at `console.warn`. Deployed servers run
  `content-log-level=warning`, which drops info-level script output, so results
  emitted with `console.log` never leave the game.
- Two halves ship together: the Go binary (`main.go` + `gotestbds/`) that runs
  headless clients, and the TypeScript SDK (`scripts/`) that addons import. The
  npm package name is `go-test-bds`; `main`/`types` both point at
  `scripts/index.ts`, so consumers compile the SDK source with their own bundler.
- Configuration precedence for the binary is flags → environment
  (`GOTESTBDS_ADDRESS`, `GOTESTBDS_BOT_NAME`, `GOTESTBDS_BOTS`,
  `GOTESTBDS_LOG_LEVEL`, `GOTESTBDS_TITLE_TOKEN_PREFIX`) → `config.toml`.
  CI and orchestrators use flags/env; `config.toml` is for local runs.
  When the title-token prefix is still empty, the viewer reads
  `bot.titleTokenPrefix` from the extensions `manifest.json`.
- Bots have **no Xbox Live identity**, so they must connect to BDS directly
  (`online-mode=false`, allowlist off) — never through a proxy that terminates
  Xbox auth. In a typical deployment that is `instance.port + 2` on
  loopback, which is why running tests never requires weakening production auth.
- The protocol is chat-based because that is the only bidirectional channel a
  Script API addon has to a client: addon → bot as a `[RUN_ACTION]` message,
  bot → addon as a `[STATUS]` message the addon cancels in
  `beforeEvents.chatSend`. Instructions carry an `id` that responses echo;
  without that correlation, concurrent instructions resolve each other's
  promises. Observation instructions return a `data` payload so tests can assert
  on what the _client_ sees rather than what the server believes.
- `scripts/__generated__/types.ts` is generated from the Go instruction structs by
  `npm run generate:types`. The generator skips unexported Go fields and parses
  `Name()` methods with named receivers — a stale file silently gives instructions
  the wrong parameter shape, which surfaces as a confusing tsc error in the
  consumer, not here. Regenerate after touching `gotestbds/instruction/`.
- `Bot.clickThrough({ until, … })` walks a form chain positionally until a
  server-observable condition holds. Prefer it over naming each button: labels
  are translated and designers change them.
- `TestContext.track(cleanup)` runs cleanups newest-first even when a test fails
  or times out, and suite-level tracks run after `teardown`. Tests that clean up
  on their last line leave fixtures behind on the first failure, which then fails
  every following test — far harder to diagnose than the original failure.
- `withTimeout` cannot preempt a timed-out test body (the runtime is
  cooperatively scheduled), so it cancels that body's in-flight instructions
  instead; otherwise a late response resolves into the next test.
- `StructuredReporter` emits `[GOTESTBDS]`-prefixed JSON lines on BDS stdout.
  `bds-manager`'s `TestRunAggregator` parses exactly those events, so changing
  the event shape is a breaking change for that consumer.
- Dragonfly/gophertunnel upgrades broke several things worth remembering: the
  `chunk` package now takes a `BlockRegistry` rather than an air runtime id
  (`world.DefaultBlockRegistry`); `block.BreakDuration` takes a
  `block.BreakContext` and counts Haste and Mining Fatigue twice there, unlike BDS,
  so the actor has its own `breakDuration`; several packet fields
  widened from `byte`/`uint32` to `int32`; and the `go:linkname` hack for
  `finaliseBlockRegistry` must be replaced with
  `world.DefaultBlockRegistry.Finalize()`.
- The `@minecraft/server` dev dependency must track the consumer's version.
  `beforeEvents.chatSend` was removed in 2.3.0 and is present again in the
  `2.9.0-beta.1.26.33-stable` line a consumer pins; the SDK depends on
  it for the status channel.
- Target lib is pre-ES2022: `Array.prototype.at` is unavailable, use
  `arr[arr.length - 1]`.
- `viewer/` is an optional in-repo web app — its own `package.json`, Vite and
  Playwright, excluded from the root `tsconfig.json` and `eslint.config.mjs` so
  the published SDK stays light — fed by the Go hub in `gotestbds/viewer` over
  SSE, not a WebSocket: the viewer only listens and `EventSource` reconnects
  itself. `viewer/PROTOCOL.md` is the normative wire contract and
  `viewer/PLAN.md` the staged roadmap. Rendering never needs a behaviour pack:
  `GameData.CustomBlocks` (`[]protocol.BlockEntry` — name plus the definition NBT
  holding `minecraft:geometry` and `material_instances`) and
  `packet.ItemRegistry` carry the custom definitions, and
  `packet.ResourcePackStack` states outright that behaviour packs are never
  downloaded. The vanilla baseline is Mojang's `bedrock-samples` pinned by tag
  and fetched into a gitignored cache — depending on it is fine, vendoring it is
  not (Minecraft EULA); it ships no `materials/`, no shaders and no font glyph
  atlas, but `metadata/vanilladata_modules/mojang-blocks.json` is the complete
  vanilla block-and-state list. Pack precedence follows `ResourcePackStack`
  order with later winning, and a subpack is the highest
  `memory_performance_tier` at or below the device tier.
- The vanilla baseline loads in the background (`assets.Start`), so a bot can
  join, tick and be driven before the pack stack exists. `Manager.Stack()` is nil
  until then and is what tick code reads; only HTTP handlers may use
  `Manager.Wait`. `/packs` and `/asset` hold early requests instead of answering
  503 because the web app asks once per page and draws placeholders for good when
  that fails.
- Headless capture runs Chromium on software SwiftShader, which sets the real
  limits. Drawing every block as an instance (~536k) made `page.screenshot()`
  exceed 30 s; emitting only air-exposed faces (~95k) brings it to ~70 ms, so
  the mesher has to cull. A PNG cannot ride the `[STATUS]` chat channel, so the
  `screenshot` instruction writes into the artifact directory and returns path,
  dimensions, bytes and tick. Playwright's `recordVideo` takes no frame rate and
  Chromium emits a video frame only when the page paints, so an app that paints
  on snapshot arrival records a time lapse; per-test segments were built and
  reverted (short tests end before a fresh page paints, leaving blank files), so
  it is one `run.webm` per run written with `--video-out` into the artifact
  directory — POSTing it to the bot loses the race against the bot's own exit at
  run end (`ECONNREFUSED`). When the hub serves the built app, hand `AppDir` to
  `http.FileServer`: a root handler that 404s anything but `/` never serves
  `/assets/*`, and a blank page reads as a stream failure.
- `gotestbds env` (package `gotestbds/env`) runs one BDS, world and bot per name
  under a detached supervisor process, which holds the server's stdin because BDS
  must never see the end of its input. Every server also binds 19132/19133 while
  `enable-lan-visibility` is on, whatever `server-port` says, so a second server
  on the machine needs it off. Processes are recorded with their start time and
  never matched by id alone. Children die with the supervisor (parent-death
  signal on Linux, a kill-on-close job on Windows). Only files BDS never writes
  may be hard-linked from the shared download, and on Windows not the executable:
  no link to a running program can be deleted there.
- `env up --viewer` runs the capture harness with `--stills`: the plain harness
  records one run and ends at `runEnd` or after 15 minutes, and an environment
  outlives both. Server packs are cached by id and version, which an add-on under
  development keeps while its files change, so each environment unpacks them into
  its own `--viewer-pack-dir`; only the vanilla baseline is shared, and `up` fetches
  it under a lock before any bot could.
- A page that draws all the time on SwiftShader takes every core: two of them on
  a four-core Windows machine stalled the bots for up to 53 seconds. `--stills`
  therefore opens the page with `paint=demand`, which keeps the meshes up to date
  and draws only for a still.
- BDS works through its console in order and answers an unknown command by quoting
  it. `env exec` relies on both: it types a command that does not exist after the
  real one, and what was logged before that answer is the real one's output. Those
  marker lines never reach `logs.bds`. A script's answer to `scriptevent` comes later
  than the command's own.
- `gotestbds mcp` (package `gotestbds/mcpserver`) only wraps `gotestbds/env`. Stdout
  belongs to the protocol, so nothing may print there. A tool must not choose a
  program to run: that is why `--bds-dir` is a flag and not a parameter. The bot
  ignores parameters it does not know, so `bot_action` checks their names first.
