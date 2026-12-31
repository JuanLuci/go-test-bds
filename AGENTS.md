# AGENTS.md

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
- A sub-chunk request answered `SubChunkResultSuccessAllAir` carries **no
  payload**, so a decode loop that skips every non-`Success` entry never retires
  it, the column's pending count never reaches zero, and every column with sky
  above it stays `partial` forever. Call `ReceiveSubChunk()` for it and leave
  only genuine failures (`ChunkNotFound`, index out of bounds) pending. Bedrock
  also never sends light — the client computes it, and dragonfly already
  implements the propagation — so anything that needs light fills it locally
  instead of reading it off the wire.
- **BDS never syncs a Script API inventory write to the client.**
  `Container.setItem`/`addItem`/`swapItems` and
  `EntityEquippable.setEquipment` all leave the client's copy stale, and no
  client-side action shakes it loose — opening the inventory screen, switching
  the held slot, jumping, breaking a block and `clear` all do nothing, and a
  deliberately-rejected `ItemStackRequest` earns a `PacketViolationWarning` and
  a kick. Only a real inventory transaction (`/give`, `/replaceitem`, a player
  move) resyncs the window, and it resyncs the whole thing. So the resync is
  forced **server-side**: `Bot.getInventory` `/replaceitem`s a marker into an
  empty slot and `clear`s it again before reading, leaving the inventory
  untouched. `{ sync: false }` reads the stale copy on purpose. This is the
  long-standing Script API sync bug (MicrosoftDocs/minecraft-creator#594),
  closed upstream but still live for these paths on 1.26.34.
- A custom block with a `minecraft:block_entity` container opens as container
  type 37, not as a chest, and takes `ContainerLevelEntity` in stack requests.
  Unlike the player inventory, BDS does push Script API writes to a block's
  container to a client that has it open.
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
  on what the *client* sees rather than what the server believes.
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
  `block.BreakContext` and applies the airborne/underwater/haste/fatigue
  multipliers itself, so callers must not re-apply them; several packet fields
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
