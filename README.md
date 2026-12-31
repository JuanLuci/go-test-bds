# go-test-bds

> **Fork status:** work in progress on the `dev` branch, aimed at letting several AI agents test Bedrock add-ons at once.
> It builds on [smell-of-curry/go-test-bds](https://github.com/smell-of-curry/go-test-bds), including changes still under review there.

A headless Minecraft Bedrock client. It joins your server, plays it like a
player, and renders what that client sees. In a browser, or as a 60 fps
video, on a machine with no Minecraft installed.

<p align="center">
  <img src="images/battle.gif" width="260" alt="A battle on a custom server, rendered from the packets the bot received">
  <img src="images/town.gif" width="260" alt="A player walking out of a stone gate into a custom city">
  <img src="images/charizard.gif" width="260" alt="A resource-pack entity, frame-stepped offline by the viewer">
</p>

<p align="center">
  <sub>No Minecraft client. The bot joined a real server. This viewer drew the frames.</sub>
</p>

Built on [gophertunnel](https://github.com/Sandertv/gophertunnel). The bot is a
real network client, so a test hits the same packets, forms, and rejections a
phone does. The viewer turns that packet stream into a three.js world: blocks,
resource-pack models, animations, skins, and the server's JSON UI.

Two pieces ship together:

- **A Go binary** that connects one or more bots.
- **A TypeScript SDK** (`go-test-bds` on npm via GitHub) that your addon imports
  to write tests: a bot wrapper, a runner, assertions, and a JSON report for CI.

Models and textures in the clips above belong to the server that was recorded.
This repo does not ship them.

## How a test runs

The addon is the test runner. The bot is a player. Chat is the wire between
them, because chat is the only bidirectional channel the Script API has to a
client.

1. **Boot a server the bot is allowed to join.** `online-mode=false`, allowlist
   off. Dial BDS directly. The bot has no Xbox Live identity, so a proxy that
   demands a Microsoft login will refuse it.
2. **Start the bots.** One process, as many clients as you ask for. They show
   up as normal players, with a stable UUID across runs so persisted player
   data still matches.
3. **Start the suite from the addon.** A script event is the usual trigger, so
   CI can fire a run from the BDS console instead of editing the pack.
4. **The addon sends an instruction as chat**, prefixed `[RUN_ACTION]`. The bot
   performs it and answers with `[STATUS]`. The addon catches that in
   `beforeEvents.chatSend` and cancels it, so the traffic never reaches other
   players. Big replies (a form with dozens of buttons) split into
   `[STATUSPART]` chunks.
5. **Every instruction carries an id.** The response echoes it. Two bots can
   act at once without resolving each other's promises, and each instruction
   can time out on its own.
6. **Assert both sides.** The Script API is what the server believes.
   Observation instructions (`getState`, `getInventory`, `getContainer`,
   `getForm`, `getBlock`, `getNearbyEntities`, `getMessages`) return what the
   _client_ was told. A desync the server cannot see is a failed test. That is
   the point.
7. **Clean up even when the test fails.** `ctx.track` runs in reverse on pass,
   fail, or timeout. Register the cleanup when you create the thing, or the
   first failure leaves entities behind and the next test fails for the wrong
   reason.
8. **Print a result CI can read.** One `[GOTESTBDS]` JSON line per event on
   stdout. A viewer, if one is attached, adds stills and a webm. Missing
   capture never fails a test.

```mermaid
sequenceDiagram
  participant CI
  participant BDS
  participant Addon
  participant Bot
  CI->>BDS: start, online-mode off
  CI->>Bot: go run
  Bot->>BDS: join as a real client
  CI->>BDS: scriptevent ns:run
  Addon->>Bot: [RUN_ACTION] over chat
  Bot->>BDS: the packets a player would send
  Bot-->>Addon: [STATUS], cancelled
  Addon->>Addon: assert server world and client view
  Addon-->>CI: [GOTESTBDS] JSON on stdout
```

An external program can drive the same bots without the addon in the loop.
`--control` (default `127.0.0.1:24781`) serves `GET /bots` and
`POST /bots/{name}/instruction`. Set `GOTESTBDS_CONTROL_TOKEN` if that port is
reachable past loopback. The header is the raw token, no `Bearer` prefix.

Use `--skin trainer.png` for a shared login skin and repeat
`--bot-skin TestBot2=opponent.png` to give an exact bot name its own PNG.
The equivalent config entry is `Skin.ByBot`; other bots keep `Skin.Path`.
Skins use the global `--skin-slim` arm model and are validated before connecting.

## Write a test

```typescript
import { assertEventually, defineSuite } from "go-test-bds";

export const shrineSuite = defineSuite({
  name: "Shrines",
  tests: [
    {
      name: "using the orb on a frozen shrine spawns its Pokémon",
      async run(ctx) {
        const shrine = { x: 2, y: 60, z: 0 };
        ctx.bot.player.dimension.setBlockType(shrine, "pack:custom_block");
        ctx.track(() =>
          ctx.bot.player.dimension.setBlockType(shrine, "minecraft:air"),
        );

        giveOrb(ctx.bot.player);
        await ctx.bot.interactWithBlock(shrine);

        await assertEventually(() => shrineHasSpawned(shrine), {
          timeoutMs: 10_000,
          description: "the shrine to spawn its Pokémon",
        });
      },
    },
  ],
});
```

Most addons talk through chained forms. Click by position and stop when the
server reaches a state you can observe, so a translation or a copy edit does
not break the test:

```typescript
await ctx.bot.clickThrough({
  until: () => getQuestStep(ctx.bot.player) === "accepted",
  description: "the quest to be accepted",
});
```

For a complete example, [`testdata/example-pack`](testdata/example-pack) is a
small add-on with a chest, a furnace and a first-use form, and
[`exampleSuite.ts`](scripts/e2e/exampleSuite.ts) tests it. The add-on has no test
code: the suite is in another pack in the same world, uses the blocks as a player
would, and counts the items on the server. CI runs both.

`bot.closeForm()` dismisses whatever is open (action, modal, or custom).

`bot.getForm()` and `bot.waitForForm()` return the menu or modal body in
`OpenForm.body`. Like the title, it preserves translated rawtext JSON so the
addon can assert the received translation keys and arguments. Custom form
elements remain in `OpenForm.content`.

To time a transition, read a compact receipt before clicking. The bot records
the response write and the next form packet read on the same monotonic clock,
before its tick queue and JSON decoding. This includes the network and server,
excludes the status reply, and cannot measure client rendering. A canceled,
failed or mismatched submission fails the timed read. Use the full form to
check which screen arrived.

```ts
const current = await bot.waitForFormReceipt();
await bot.clickButton("Next", { hover: false });
const next = await bot.waitForFormReceipt(current.sequence);
const page = await bot.waitForForm();
assertEquals(page.title, "Page 2");
assertEquals(next.buttonCount, page.buttons?.length);
```

## Run it

New here? [Test an add-on in ten minutes](AGENTS.md#test-an-add-on-in-ten-minutes) goes
from an empty folder to a passing test, also in GitHub Actions.

Start the bot against BDS, not against a proxy:

```bash
go run . --address 127.0.0.1:19134 --name "Test Bot" --bots 1
```

For a NetherNet server such as BDS 26.70, pass its HTTP signaling URL
(`--address http://127.0.0.1:19132`). A plain `host:port` still uses RakNet.

Flags win, then environment (`GOTESTBDS_ADDRESS`, `GOTESTBDS_BOT_NAME`,
`GOTESTBDS_BOTS`, `GOTESTBDS_LOG_LEVEL`), then `config.toml`.

Item clicks use `auth-input` by default for BDS. For servers that accept air/block
clicks only through the legacy inventory handler (for example Dragonfly 0.11.6),
set `--item-interaction-transport inventory-transaction`. The equivalent environment
variable is `GOTESTBDS_ITEM_INTERACTION_TRANSPORT`; the TOML key is
`ItemInteractionTransport` under `[Network]`. The Go API exposes
`Test.ItemInteractionTransport` and `Actor.SetItemInteractionTransport` with the
`actor.ItemInteractionAuthInput` / `actor.ItemInteractionInventoryTransaction`
constants. This is an explicit per-session setting: server addresses, resource
packs, and authoritative-inventory flags do not select it automatically. Both
modes send each click once and preserve queued action order. Entity interactions
and item releases retain their standalone inventory-transaction encoding.

Install the SDK in the addon:

```bash
npm i github:smell-of-curry/go-test-bds
```

Wait for the join, then run the suite:

```typescript
import { Bot, runSuites } from "go-test-bds";

const bot = await Bot.waitForJoin("Test Bot", { timeoutMs: 60_000 });
const result = await runSuites([shrineSuite], { bots: [bot] });
```

Fire that from a script event:

```
scriptevent yourns:run {"runId":"ci-123"}
```

### One environment per agent

Two test runs cannot share a server: they would overwrite each other's world and
logs. `env` gives each one its own BDS, fresh world and bot, on ports it picks
itself, and returns once the server has seen the bot join:

```bash
go build -o "bin/gotestbds$(go env GOEXE)" .
bin/gotestbds env up --name agent-1 --pack ./my_addon.mcaddon
bin/gotestbds env exec --name agent-1 "scriptevent yourns:run {}"
bin/gotestbds env list
bin/gotestbds env down --name agent-1
```

`up` prints JSON with the ports, the log paths and `controlAddress`, the base URL
of the instruction API described above. `exec` runs one server command and prints
the lines it produced, plus a `cursor`: the byte in `logs.bds` where they end, and
where to look for what a script prints later. `down` stops only what that
environment started and deletes its folder, or keeps the world and logs with
`--keep`.

- `--pack` takes a pack folder, a folder of packs, or a `.mcpack`, `.mcaddon` or
  `.zip`. The files are copied, so run `down` and `up` again after a change.
- `--property key=value` sets anything else in `server.properties`. Defaults are
  creative, peaceful and a view distance of 4.
- `--viewer` also starts a [viewer](#watch-a-run), so that the bot can take
  screenshots. See below.
- BDS is downloaded from Mojang once, under the
  [Minecraft EULA](https://www.minecraft.net/eula), and shared. The version is
  pinned; `--bds-version latest` or `--bds-dir <folder>` picks another.
- Everything lives below `--root`, `GOTESTBDS_ENV_ROOT` or your user cache.
- With a small add-on an environment takes about 500 MB of memory, and four at once
  peaked at 2 GB. The [swarm check](.github/workflows/swarm.yml) measures it: four
  agents on one runner, ten runs each.

Works on Linux and Windows. The server only takes joins from this machine, because
it runs without checking accounts. `--property server-ip=` opens it to your network.

#### Screenshots in an environment

Build the viewer once. It needs Node.js:

```bash
cd viewer
npm ci && npx playwright install chromium
npm run build && npm run build:capture
```

`env up --viewer` then gives the environment its own viewer on its own port, and
returns once that shows the world. The `screenshot` instruction answers with the
picture's `file`, which goes when the environment does. Open `viewerAddress` from
the JSON to watch along.

- The program looks for the `viewer` folder beside its own (`bin/gotestbds` finds
  `viewer`). `--viewer-dir` or `GOTESTBDS_VIEWER_DIR` names another.
- The first start downloads the vanilla textures and fails without them. All
  environments share that copy. Your packs are unpacked for each one, so a changed
  texture shows up without a new pack version.
- Each viewer is a browser that draws without a graphics card. It takes about 1 GB
  of memory, and starting it or taking a picture keeps the processor busy. Leave it
  out where pictures do not matter.
- It takes stills only. For a video, run the bot and the
  [capture harness](viewer/README.md#capture-harness) yourself.

### Let an agent run the test

`gotestbds mcp` gives an agent such as Claude Code the same environments and bot as
[MCP](https://modelcontextprotocol.io) tools:

```bash
claude mcp add gotestbds -- /path/to/bin/gotestbds mcp
```

With them it can start an environment with your packs, run server commands, look at,
place and use blocks, answer forms, move items, and read the server log with its
script errors. `bot_action` reaches every other bot instruction.

- It speaks over stdin and stdout only, and no tool runs a shell command. Tools can
  read packs from any folder that your user can read.
- Environments outlive the connection, so an agent has to stop what it started.
  `gotestbds env list` shows what is left.
- `--root`, `--bds-version`, `--bds-dir` and `--viewer-dir` work as they do for `env up`, but only
  for whoever sets up the server, not for the agent.
- `screenshot` needs an environment that was started with `viewer`, and a viewer
  that is [built](#screenshots-in-an-environment).

### What you can ask the bot to do

| Act                                                            | Observe                                    |
| -------------------------------------------------------------- | ------------------------------------------ |
| Chat, run a command, jump, sneak, hold movement                | Position, dimension, rotation (`getState`) |
| Path to a block, look at a block, entity, or point             | The block the client has (`getBlock`)      |
| Break, place, interact with a block or entity, attack          | Nearby entities                            |
| Open inventory transactions, change the held slot              | Inventory, including a forced resync       |
| Wait for a form, click by text or index, walk a chain, dismiss | The open form, recent chat                 |

Anything the wrapper does not cover yet is still reachable with `runAction` /
`runActionForData`. Instruction parameter types are generated from the Go
structs (`npm run generate:types`), so the two sides cannot drift.

## What the client is actually told

An observation is only as good as what BDS pushes.

- **Blocks** arrive. With `block-network-ids-are-hashes` (the BDS default) a
  chunk palette holds hashes, and chunks arrive through sub-chunk requests. The
  bot handles both, plus `UpdateSubChunkBlocks` for edits the server makes
  itself.
- **Inventory does not.** A Script API write (`Container.setItem`, `addItem`,
  `swapItems`, `EntityEquippable.setEquipment`) leaves the client's copy stale,
  and no client action forces a refresh. Only a real inventory transaction,
  such as `/give` or `/replaceitem`, resyncs the window, and it resyncs all of
  it. `Bot.getInventory` forces one server-side (a marker item, added and
  cleared) before reading. Pass `{ sync: false }` to read the stale copy on
  purpose. That is how you assert what the client has _not_ been told.

## Watch a run

`--viewer` opens an HTTP hub (default `127.0.0.1:24680`) that streams world
snapshots and, with `--viewer-app`, serves the three.js app:

```
http://127.0.0.1:24680/?bot=Test%20Bot
```

`C` cycles first-person, follow, and orbit. From a test:

```typescript
await ctx.screenshot("after-the-shrine-lights-up");
```

That returns null when nobody is rendering. The same test runs in CI with or
without a viewer. Stills and one `run.webm` show up as artefacts on `testEnd`
and `runEnd`.

The first run with `--viewer` downloads the vanilla textures. Bots join and take
instructions meanwhile; the page says "loading textures…" and a screenshot waits
for them until its timeout. If the download fails, the bots carry on and the
viewer draws placeholders until the next start. To record from the first second,
download them beforehand, from this repository:

```bash
go run ./cmd/fetch-baseline artifacts/.cache   # <viewer artefacts>/.cache
```

Pack-specific HUD, title tokens, and form routing live in an extension
directory (`--viewer-extensions`). The viewer paints the server's JSON UI
without per-pack code. The extension API is in
[viewer/README.md](viewer/README.md#viewer-extensions).

## Render a short

Record a take while the bot plays, then render it later. Film mode does not
open a live stream. It replays the recording on a virtual clock, one output
frame at a time, so motion, animation, particles, and the sky all read virtual
time. The default camera is the actor. A camera track replaces it after the
fact, so you can re-shoot the camera without playing the scene again. Software
GL is enough (`--gpu` defaults to SwiftShader).

Build the viewer once (`cd viewer && npm install && npm run build`). Record
from the repo root while the bot plays:

```bash
go run . --viewer --viewer-app ./viewer/dist --record ./take \
  --address 127.0.0.1:19134 --name "Test Bot"
```

Render that take afterwards, from `viewer/`:

```bash
npm run film -- render \
  --take ../take --bot "Test Bot" \
  --from 0 --to 8 \
  --width 1080 --height 1920 --fps 60 \
  --out ./clip.mp4
```

Odd sizes are padded by one pixel for the encoder. Diagnostic HUD, name tags,
and view bobbing stay off unless you ask for them. Details are in
[viewer/README.md](viewer/README.md#film-mode).

This is enough to film a server that has no real client in the loop. Bots
stage the scene and record the take. The viewer renders every frame. A separate
editor can lay titles, music, and a generated voice on top. That editor is not
this repo. The picture is.

<p align="center">
  <img src="images/short.jpg" width="280" alt="A finished vertical short. The city footage is the viewer. The title sits on top.">
</p>

<p align="center">
  <sub>A promo short cut from a take like the clips above. Footage from this viewer. Type and voice from elsewhere.</sub>
</p>

## Report to CI

`StructuredReporter` writes one JSON object per event, prefixed `[GOTESTBDS]`:

```
[GOTESTBDS]{"kind":"testEnd","suite":"Shrines","name":"...","status":"passed","durationMs":812}
[GOTESTBDS]{"kind":"runEnd","runId":"ci-123","totals":{"total":1,"passed":1,"failed":0,"skipped":0}}
```

Whatever supervises BDS tails stdout and decides the build. No log scraping.

| Module        | Role                                                                                     |
| ------------- | ---------------------------------------------------------------------------------------- |
| `bot.ts`      | Actions and observations                                                                 |
| `runner.ts`   | Suites, timeouts, tag filters, hooks, `ctx.track`, `ctx.screenshot`                      |
| `assert.ts`   | `assertNearPosition`, `assertBlockAt`, `assertEventually`, and the usual equality checks |
| `wait.ts`     | `waitFor`, `waitForValue`, `retry`, `sleep`. Timeouts name what they were waiting for    |
| `reporter.ts` | `ConsoleReporter` for humans, `StructuredReporter` for CI                                |
| `protocol.ts` | The chat envelope, if you are building your own client                                   |

You should not build that envelope by hand. Use `Bot`.

## License

[ISC](https://www.isc.org/licenses/).

## Compare with a real client

The optional shadow proxy forwards a real Bedrock client's packets to a local
BDS and mirrors its state into the viewer. The real client owns movement; the
viewer actor stays passive. This is a development listener without Xbox
authentication, intended for a trusted local test server.

```sh
go run . --address 127.0.0.1:19132 --shadow-listen 127.0.0.1:19133 \
  --viewer --viewer-address 127.0.0.1:19140 --viewer-app viewer/dist
```

Connect Minecraft to port 19133. Resource packs are downloaded during the
initial probe; repeat `--shadow-pack /path/to/pack` to use local pack archives or
directories instead. Environment equivalents are `GOTESTBDS_SHADOW_LISTEN` and
`GOTESTBDS_SHADOW_PACKS` (comma-separated paths).

For pixel-font UI rendering, set `GOTESTBDS_VIEWER_FONT_DIR` to a directory
containing `Mojangles.ttf`, `default8.png`, and `default8.json` (when present)
from your installed client before starting the viewer
host. No Minecraft font is bundled. Without it, labels use the system fallback.
The same variable enables the optional font raster tests in `viewer/`.

Recovered real-client observations and outstanding comparison work are in
[viewer/FINDINGS-jsonui.md](viewer/FINDINGS-jsonui.md). Automated regression
checks do not establish complete visual parity with every Bedrock screen.
