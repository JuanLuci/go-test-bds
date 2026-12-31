import {
  BlockPermutation,
  BlockVolume,
  type Container,
  GameMode,
  ItemStack,
  system,
  type Vector3,
  world,
} from "@minecraft/server";
import { ActionFormData, MessageFormData } from "@minecraft/server-ui";
import {
  assert,
  assertContains,
  assertDefined,
  assertEquals,
  assertEventually,
  assertInRange,
  assertNearPosition,
  assertThrows,
  Bot,
  type BotItemStack,
  type BotState,
  defineSuite,
  InstructionError,
  runAction,
  seconds,
  sleep,
  type TestSuite,
  ticks,
  waitFor,
} from "../index";

/** Name of the first bot. Must match the Go binary `--name` / GOTESTBDS_BOT_NAME. */
export const BOT_NAME = "TestBot";

/** Lists the filled slots the server has in a container. */
function serverSlots(container: Container): string {
  const slots: string[] = [];
  for (let slot = 0; slot < container.size; slot++) {
    const item = container.getItem(slot);
    if (item) slots.push(`${slot}: ${item.amount} ${item.typeId}`);
  }
  return slots.join(", ");
}

/** Lists the filled slots the bot reports, written like {@link serverSlots}. */
function botSlots(items: BotItemStack[]): string {
  return items
    .map(({ slot, count, name }) => `${slot}: ${count} ${name}`)
    .join(", ");
}

/**
 * Where the server had the bot at each spawn, and the bot's first answer.
 *
 * Asked at the spawn itself: {@link Bot.waitForJoin} and {@link Bot.rejoin} only
 * return once the two agree, and the server soon corrects a wrong height.
 */
const spawns: { server: Vector3; bot: Promise<BotState> }[] = [];
world.afterEvents.playerSpawn.subscribe(({ player, initialSpawn }) => {
  if (!initialSpawn || player.name !== BOT_NAME) return;
  spawns.push({ server: player.location, bot: new Bot(player).getState() });
});

/**
 * Protocol smoke suite exercised by the CI fixture pack against a live BDS.
 *
 * Asserts server-observable outcomes only: what the Script API sees after the
 * bot acts over the chat wire protocol.
 */
export const protocolSuite: TestSuite = defineSuite({
  name: "protocol",
  timeoutMs: seconds(60),
  tests: [
    {
      name: "bot name matches the expected offline identity",
      run(ctx) {
        assertEquals(ctx.bot.name, BOT_NAME, "bot display name");
        assert(ctx.bot.isConnected, "bot should still be connected");
      },
    },
    {
      name: "chat round-trips into server chatSend",
      async run(ctx) {
        const message = `e2e-ping-${ctx.runId}`;
        let seen = false;

        const sub = world.beforeEvents.chatSend.subscribe((event) => {
          if (event.sender.id !== ctx.bot.player.id) return;
          if (event.message !== message) return;
          seen = true;
        });
        ctx.track(() => world.beforeEvents.chatSend.unsubscribe(sub));

        await ctx.bot.chat(message);
        await assertEventually(() => seen, {
          timeoutMs: seconds(15),
          description: `chatSend to observe "${message}"`,
        });
      },
    },
    {
      name: "server teleport moves the player as Script API sees it",
      async run(ctx) {
        const before = ctx.bot.player.location;
        const x = Math.floor(before.x) + 8;
        const z = Math.floor(before.z) + 8;
        // On the surface: every run has a new world, and keeping the height
        // buries the bot where the ground rises. A chest that a later test puts
        // at its feet is then under solid ground, and the server won't open it.
        const ground = ctx.bot.player.dimension.getTopmostBlock({ x, z });
        assertDefined(ground, "server should have ground at the destination");
        const dest = { x: x + 0.5, y: ground.location.y + 1, z: z + 0.5 };
        ctx.bot.player.teleport(dest);
        await assertEventually(
          () => {
            try {
              assertNearPosition(ctx.bot.player.location, dest, 1.5);
              return true;
            } catch {
              return false;
            }
          },
          {
            timeoutMs: seconds(10),
            description: "player location to match teleport destination",
          },
        );
      },
    },
    {
      name: "action form opens and clickFormButton answers it",
      async run(ctx) {
        const form = new ActionFormData()
          .title("GoTestBDS E2E")
          .body("Click Confirm so the protocol path is covered.")
          .button("Confirm")
          .button("Cancel");

        // Show without awaiting — the bot must answer before show() resolves.
        const shown = form.show(ctx.bot.player);
        const before = await ctx.bot.waitForFormReceipt(0, seconds(15));
        assertEquals(before.buttonCount, 2, "first receipt button count");
        assert(before.bytes > 0, "first receipt includes a payload size");
        assert(before.elapsedMs === undefined, "initial receipt has no timing");
        const open = await ctx.bot.waitForForm(seconds(15));
        assertContains(open.title, "GoTestBDS E2E", "open form title");
        const clicked = await ctx.bot.clickButton("Confirm");
        assertEquals(clicked.text, "Confirm", "clicked button label");

        const response = await shown;
        assert(!response.canceled, "form response should not be canceled");
        assertEquals(response.selection, 0, "Confirm is button index 0");

        const next = new ActionFormData()
          .title("Confirmed")
          .button("Done")
          .show(ctx.bot.player);
        const after = await ctx.bot.waitForFormReceipt(
          before.sequence,
          seconds(15),
        );
        assertEquals(after.sequence, before.sequence + 1, "next form sequence");
        assertDefined(after.elapsedMs, "bot measured the transition");
        assert(after.elapsedMs >= 0, "bot measured a nonnegative duration");
        assertEquals(after.buttonCount, 1, "second receipt button count");
        const confirmation = await ctx.bot.waitForForm(seconds(15));
        assertContains(
          confirmation.title,
          "Confirmed",
          "receipt leaves the form open",
        );
        await ctx.bot.closeForm();
        await next;

        // No-op without a viewer, which is how this suite usually runs.
        await ctx.screenshot("form-answered");
      },
    },
    {
      name: "a block the server places reaches the bot",
      async run(ctx) {
        const state = await ctx.bot.getState();
        const pos = {
          x: Math.floor(state.position.x),
          y: Math.floor(state.position.y) - 1,
          z: Math.floor(state.position.z),
        };

        const dimension = ctx.bot.player.dimension;
        const before = dimension.getBlock(pos);
        assertDefined(before, "server should see the block below the bot");
        const restore = before.typeId;
        ctx.track(() => dimension.getBlock(pos)?.setType(restore));

        dimension.getBlock(pos)?.setType("minecraft:gold_block");
        await assertEventually(
          async () => (await ctx.bot.getBlock(pos)).name.includes("gold_block"),
          {
            timeoutMs: seconds(15),
            description: "the placed gold block to reach the bot",
          },
        );

        // Aim at the subject first: a still of a bot looking the other way
        // proves nothing about the block the test just placed.
        await ctx.bot.lookAt(pos);
        await ctx.screenshot("gold-block");
      },
    },
    {
      name: "an item the server gives reaches the bot inventory",
      async run(ctx) {
        const inventory = ctx.bot.player.getComponent("minecraft:inventory");
        assertDefined(inventory, "player should have an inventory");
        const container = inventory.container;
        assertDefined(container, "inventory should have a container");
        ctx.track(() => container.clearAll());

        container.clearAll();
        container.setItem(0, new ItemStack("minecraft:diamond", 5));

        const synced = await ctx.bot.getInventory();
        assert(
          synced.items.some(
            (item) => item.name.includes("diamond") && item.count === 5,
          ),
          `bot should see 5 diamonds, saw ${JSON.stringify(synced.items)}`,
        );
      },
    },
    {
      name: "inventoryAction reports what the server decided",
      async run(ctx) {
        const items = ctx.bot.player.getComponent(
          "minecraft:inventory",
        )?.container;
        assertDefined(items, "player should have an inventory");
        ctx.track(() => items.clearAll());

        const state = await ctx.bot.getState();
        const pos = {
          x: Math.floor(state.position.x),
          // The bot may stand on a low block such as mud.
          y: Math.floor(state.position.y - 0.01),
          z: Math.floor(state.position.z),
        };
        const block = ctx.bot.player.dimension.getBlock(pos);
        assertDefined(block, "server should see the block below the bot");
        const restore = block.typeId;
        ctx.track(() => block.setType(restore));
        block.setType("minecraft:chest");
        const chest = block.getComponent("minecraft:inventory")?.container;
        assertDefined(chest, "chest should have a container");
        ctx.track(() => chest.clearAll());
        await assertEventually(
          async () => (await ctx.bot.getBlock(pos)).name.includes("chest"),
          { timeoutMs: seconds(15), description: "the chest to reach the bot" },
        );

        // Puts three items in the first slot, on the server and in the bot.
        const give = async (type: string) => {
          items.clearAll();
          items.setItem(0, new ItemStack(type, 3));
        };
        const moveFirstSlot = async (inventory: string, index: number) => {
          await runAction(ctx.bot.player, "inventoryAction", {
            action: "move",
            count: 3,
            source: { inventory: "inventory", index: 0 },
            destination: { inventory, index },
          });
        };

        await give("minecraft:diamond");
        await ctx.bot.lookAt(pos);
        await ctx.bot.interactWithBlock(pos);
        ctx.track(async () => {
          await runAction(ctx.bot.player, "closeContainer", {});
        });
        // waitFor, not assertEventually: a rejection must keep its message.
        await waitFor(
          async () => {
            try {
              await moveFirstSlot("container", 4);
              return true;
            } catch (error) {
              // Nothing is sent until the chest is open.
              if (String(error).includes("unknown inventory")) return false;
              throw error;
            }
          },
          {
            timeoutMs: seconds(15),
            // A solid block on top keeps a chest shut.
            description: `the chest below ${block.above()?.typeId} to open`,
          },
        );
        // No polling: success means the server has already moved the items.
        assertEquals(chest.getItem(4)?.amount, 3, "items in the chest");
        assert(!items.getItem(0), "server emptied the source slot");

        await give("minecraft:emerald");
        await moveFirstSlot("inventory", 10);
        assertEquals(items.getItem(10)?.amount, 3, "items in slot 10");

        // The client is not told that a script emptied the slot, so the bot
        // asks for a stack the server no longer has.
        await give("minecraft:emerald");
        items.setItem(0, undefined);
        let failure: unknown;
        try {
          await moveFirstSlot("inventory", 10);
        } catch (error) {
          failure = error;
        }
        assert(
          failure instanceof InstructionError &&
            failure.status === "error" &&
            /with status [1-9]\d*/.test(failure.message),
          `a rejected move should report its status, got ${String(failure)}`,
        );
        assert(!items.getItem(10), "server should not have moved anything");
      },
    },
    {
      name: "the bot's inventory copy follows its own moves",
      async run(ctx) {
        const items = ctx.bot.player.getComponent(
          "minecraft:inventory",
        )?.container;
        assertDefined(items, "player should have an inventory");
        ctx.track(() => items.clearAll());

        const state = await ctx.bot.getState();
        // round, not floor: the bot may still be at the height of a chest it
        // stood on, which is lower than the full block put back there.
        const pos = {
          x: Math.floor(state.position.x),
          y: Math.round(state.position.y) - 1,
          z: Math.floor(state.position.z),
        };
        const block = ctx.bot.player.dimension.getBlock(pos);
        assertDefined(block, "server should see the block below the bot");
        // A chest does not open under a solid block, and an earlier teleport
        // can leave the bot inside the terrain.
        for (const above of [block.above(1), block.above(2)]) {
          assertDefined(above, "server should see the blocks around the bot");
          const terrain = above.permutation;
          ctx.track(() => above.setPermutation(terrain));
          above.setType("minecraft:air");
        }
        const ground = block.permutation;
        ctx.track(() => block.setPermutation(ground));
        block.setType("minecraft:chest");
        const chest = block.getComponent("minecraft:inventory")?.container;
        assertDefined(chest, "chest should have a container");
        ctx.track(() => chest.clearAll());
        await assertEventually(
          async () => (await ctx.bot.getBlock(pos)).name.includes("chest"),
          { timeoutMs: seconds(15), description: "the chest to reach the bot" },
        );

        items.clearAll();
        items.setItem(0, new ItemStack("minecraft:diamond", 3));
        chest.setItem(4, new ItemStack("minecraft:emerald", 6));
        await ctx.bot.lookAt(pos);
        await ctx.bot.interactWithBlock(pos);
        ctx.track(async () => {
          await runAction(ctx.bot.player, "closeContainer", {});
        });
        await assertEventually(
          async () => (await ctx.bot.getContainer())?.items.length === 1,
          {
            timeoutMs: seconds(15),
            description: `the chest at y=${pos.y} to open for a bot at y=${state.position.y}`,
          },
        );

        const move = async (
          count: number,
          source: { inventory: string; index: number },
          destination: { inventory: string; index: number },
        ) => {
          await runAction(ctx.bot.player, "inventoryAction", {
            action: "move",
            count,
            source,
            destination,
          });
        };
        const assertInSync = async (after: string) => {
          const inventory = await ctx.bot.getInventory();
          assertEquals(
            botSlots(inventory.items),
            serverSlots(items),
            `the bot's inventory after ${after}`,
          );
          const container = await ctx.bot.getContainer();
          assertDefined(container, "the chest should still be open");
          assertEquals(
            botSlots(container.items),
            serverSlots(chest),
            `the bot's view of the chest after ${after}`,
          );
        };
        const held = { inventory: "inventory", index: 0 };
        const main = { inventory: "inventory", index: 10 };
        const inChest = (index: number) => ({ inventory: "container", index });

        await assertInSync("opening the chest");

        await move(2, held, inChest(5));
        assertEquals(chest.getItem(5)?.amount, 2, "items in chest slot 5");
        await assertInSync("moving part of a stack");

        // The slot was only just filled, so this needs the server's stack ID.
        await move(1, inChest(5), main);
        assertEquals(items.getItem(10)?.amount, 1, "items in slot 10");
        await assertInSync("moving on from a filled slot");

        await move(1, inChest(5), inChest(7));
        assert(!chest.getItem(5), "server emptied chest slot 5");
        await assertInSync("emptying a slot");

        // BDS accepts this one, so the count has to come from its answer.
        await move(9, main, inChest(0));
        await assertInSync("asking for more than the slot holds");

        await assertThrows(
          () => move(1, held, inChest(4)),
          "moving a diamond onto emeralds",
        );
        await assertInSync("a rejected move");

        const before = chest.getItem(0)?.amount ?? 0;
        await move(1, held, inChest(0));
        assertEquals(chest.getItem(0)?.amount, before + 1, "merged items");
        await assertInSync("moving onto the same item");
      },
    },
    {
      name: "dismissForm closes an open action form",
      async run(ctx) {
        const form = new ActionFormData()
          .title("GoTestBDS Dismiss")
          .body("This form should be closed without a selection.")
          .button("Leave me");

        const shown = form.show(ctx.bot.player);
        await ctx.bot.waitForForm(seconds(15));
        await ctx.bot.closeForm();

        const response = await shown;
        assert(response.canceled, "dismissed form should report canceled");
      },
    },
    {
      name: "dismissForm closes an open modal form",
      async run(ctx) {
        const form = new MessageFormData()
          .title("GoTestBDS Modal Dismiss")
          .body("Modal should dismiss without a button press.")
          .button1("Yes")
          .button2("No");

        const shown = form.show(ctx.bot.player);
        await ctx.bot.waitForForm(seconds(15));
        await ctx.bot.dismissForm();

        const response = await shown;
        assert(response.canceled, "dismissed modal should report canceled");
      },
    },
    {
      name: "a bot that dies comes back",
      async run(ctx) {
        const { player } = ctx.bot;
        let respawned = false;
        const sub = world.afterEvents.playerSpawn.subscribe((event) => {
          if (event.player.id === player.id) respawned = true;
        });
        ctx.track(() => world.afterEvents.playerSpawn.unsubscribe(sub));

        // Nothing kills a creative player.
        const mode = player.getGameMode();
        ctx.track(() => player.setGameMode(mode));
        player.setGameMode(GameMode.Survival);
        assert(player.kill(), "the server should kill the player");
        await assertEventually(() => respawned, {
          timeoutMs: seconds(20),
          description: "the player to respawn",
        });
        await assertEventually(
          async () => {
            const { health, position } = await ctx.bot.getState();
            const { x, z } = player.location;
            return health > 0 && Math.hypot(position.x - x, position.z - z) < 1;
          },
          {
            timeoutMs: seconds(10),
            description: "the bot to be alive where the server has it",
          },
        );
      },
    },
    {
      name: "intentional rejoin replaces the old player session",
      timeoutMs: seconds(100),
      async run(ctx) {
        const items = ctx.bot.player.getComponent(
          "minecraft:inventory",
        )?.container;
        assertDefined(items, "player should have an inventory");
        const { id } = ctx.bot.player;
        ctx.bot.player.addTag("gotestbds:rejoin");
        items.setItem(5, new ItemStack("minecraft:diamond", 3));

        const returned = await ctx.bot.rejoin({
          actionTimeoutMs: seconds(15),
          // A bot that leaves without a word stays online for 20 seconds.
          leaveTimeoutMs: seconds(10),
          joinTimeoutMs: seconds(45),
        });
        ctx.bots[0] = returned;
        const state = await returned.getState({ timeoutMs: seconds(15) });
        assertDefined(state.position, "the replacement client answers actions");

        // A new session, but the same player with everything it had.
        const { player } = returned;
        assertEquals(player.id, id, "player id");
        assert(player.removeTag("gotestbds:rejoin"), "the tag should be kept");
        const kept = player.getComponent("minecraft:inventory")?.container;
        assertEquals(kept?.getItem(5)?.amount, 3, "items in slot 5");
        kept?.setItem(5, undefined);
      },
    },
    {
      name: "the bot knows where it is as soon as it joins",
      async run() {
        // The first join, as a player the server had never seen, and the rejoin.
        assert(spawns.length >= 2, "both joins should be recorded");
        for (const { server, bot } of spawns) {
          const { position } = await bot;
          assertNearPosition(position, server, 1, "first position");
        }
      },
    },
    {
      name: "the bot jumps, flies and lands like a player",
      async run(ctx) {
        const { player } = ctx.bot;
        const before = player.location;
        const x = Math.floor(before.x);
        const z = Math.floor(before.z);
        const y = 200;
        const floor = new BlockVolume(
          { x: x - 2, y: y - 1, z: z - 2 },
          { x: x + 2, y: y - 1, z: z + 6 },
        );
        player.dimension.fillBlocks(floor, "minecraft:stone");
        ctx.track(() => {
          player.teleport(before);
          player.dimension.fillBlocks(floor, "minecraft:air");
        });

        // Where the server has the player on every tick after the act, until it
        // has been on the ground for a second.
        const follow = async (act: () => void): Promise<Vector3[]> => {
          const start = { x: x + 0.5, y, z: z + 0.5 };
          player.teleport(start, { rotation: { x: 0, y: 0 } });
          await sleep(seconds(1));
          const path: Vector3[] = [];
          const watch = system.runInterval(() => {
            const { location: at } = player;
            path.push({ x: at.x, y: at.y - y, z: at.z - start.z });
          });
          ctx.track(() => system.clearRun(watch));
          act();
          await assertEventually(() => path.some((at) => at.y > 0.1), {
            description: "the bot to leave the ground",
          });
          await assertEventually(
            () =>
              path.length > 20 && path.slice(-20).every((at) => at.y < 0.01),
            { description: "the bot to stay on the ground" },
          );
          system.clearRun(watch);
          return path;
        };
        const top = (path: Vector3[]) => Math.max(...path.map((at) => at.y));

        // A player gets 1.25 high. A busy server can miss the highest tick.
        const jump = await follow(() => void ctx.bot.jump());
        assertInRange(top(jump), 1.1, 1.26, "highest point of a jump");

        const flight = await follow(() =>
          player.applyKnockback({ x: 0, z: 1 }, 0.6),
        );
        const landed = flight.findIndex(
          (at, tick) => tick > 0 && at.y < 0.01 && flight[tick - 1].y > 0.01,
        );
        const after = flight.slice(landed);
        assertInRange(top(after), 0, 0.01, "height after landing");
        const distances = after.map((at) => at.z);
        const end = distances[distances.length - 1];
        assertInRange(
          Math.max(...distances) - end,
          0,
          0.02,
          "slide back after landing",
        );
      },
    },
    {
      name: "the bot mines a block like a player",
      async run(ctx) {
        const { player } = ctx.bot;
        const before = player.location;
        const mode = player.getGameMode();
        const x = Math.floor(before.x);
        const z = Math.floor(before.z);
        const y = 200;
        const floor = new BlockVolume(
          { x: x - 1, y: y - 1, z: z - 1 },
          { x: x + 1, y: y - 1, z: z + 3 },
        );
        const place = { x, y, z: z + 2 };
        const setBlock = (type: string) =>
          player.dimension.setBlockType(place, type);
        const block = () => player.dimension.getBlock(place)?.typeId;
        player.dimension.fillBlocks(floor, "minecraft:stone");
        ctx.track(() => {
          player.removeEffect("minecraft:mining_fatigue");
          player.setGameMode(mode);
          player.teleport(before);
          setBlock("minecraft:air");
          player.dimension.fillBlocks(floor, "minecraft:air");
        });
        player.setGameMode(GameMode.Survival);
        player.teleport({ x: x + 0.5, y, z: z + 0.5 });

        const mine = async () => {
          setBlock("minecraft:dirt");
          await sleep(seconds(1));
          await ctx.bot.lookAt({ x: x + 0.5, y: y + 0.5, z: z + 2.5 });
          await ctx.bot.breakBlock(place);
          await assertEventually(() => block() === "minecraft:air", {
            timeoutMs: seconds(2),
            description: "the server to break the dirt",
          });
        };

        // The server goes on mining at the place until the bot lets go.
        await mine();
        setBlock("minecraft:dirt");
        await sleep(seconds(2));
        assertEquals(block(), "minecraft:dirt", "block put back by a script");

        // It puts a block back that breaks too early.
        player.addEffect("minecraft:mining_fatigue", 600, { amplifier: 0 });
        await mine();
      },
    },
    {
      name: "a click stops where the click of a player does",
      async run(ctx) {
        const { player } = ctx.bot;
        const { dimension } = player;
        const before = player.location;
        const x = Math.floor(before.x);
        const z = Math.floor(before.z);
        const y = 200;
        const place = { x, y, z: z + 2 };
        const floor = new BlockVolume(
          { x: x - 1, y: y - 1, z: z - 1 },
          { x: x + 1, y: y - 1, z: z + 3 },
        );
        const wall = new BlockVolume(
          { x: x - 1, y, z: z + 3 },
          { x: x + 1, y: y + 1, z: z + 3 },
        );
        const clicked: string[] = [];
        const sub = world.beforeEvents.playerInteractWithBlock.subscribe(
          (event) => {
            if (event.player.id !== player.id) return;
            clicked.push(event.block.typeId);
            // A sign would open its text.
            event.cancel = true;
          },
        );
        ctx.track(() => {
          world.beforeEvents.playerInteractWithBlock.unsubscribe(sub);
          player.teleport(before);
          dimension.setBlockType(place, "minecraft:air");
          dimension.fillBlocks(wall, "minecraft:air");
          dimension.fillBlocks(floor, "minecraft:air");
        });
        dimension.fillBlocks(floor, "minecraft:grass_block");
        dimension.fillBlocks(wall, "minecraft:stone");
        player.teleport({ x: x + 0.5, y, z: z + 0.5 });

        // Measured in the game, with the wall behind the block. Height is where
        // the bot aims in the middle of the block.
        const standing: Record<string, Record<string, string>> = {
          "minecraft:lever": { lever_direction: "up_north_south" },
          "minecraft:torch": { torch_facing_direction: "top" },
        };
        const cases: [block: string, height: number, hit: string][] = [
          ["minecraft:lever", 0.3, "minecraft:lever"],
          ["minecraft:torch", 0.3, "minecraft:torch"],
          ["minecraft:torch", 0.95, "minecraft:stone"],
          ["minecraft:short_grass", 0.3, "minecraft:short_grass"],
          ["minecraft:short_grass", 0.95, "minecraft:stone"],
          ["minecraft:standing_sign", 0.5, "minecraft:standing_sign"],
          ["minecraft:rail", 0.05, "minecraft:rail"],
          ["minecraft:rail", 0.6, "minecraft:stone"],
        ];
        for (const [block, height, hit] of cases) {
          dimension.setBlockPermutation(
            place,
            BlockPermutation.resolve(block, standing[block]),
          );
          await sleep(ticks(15));
          assertEquals(dimension.getBlock(place)?.typeId, block, "placed");
          await ctx.bot.lookAt({ x: x + 0.5, y: y + height, z: z + 2.5 });
          clicked.length = 0;
          await runAction(player, "interact", {});
          await assertEventually(() => clicked.length > 0, {
            description: `a click at ${block}, ${height} high`,
          });
          assertEquals(clicked[0], hit, `click at ${block}, ${height} high`);
        }
      },
    },
    {
      name: "a script hears of the jump and sneak buttons",
      async run(ctx) {
        const { player } = ctx.bot;
        let events: string[] = [];
        const sub = world.afterEvents.playerButtonInput.subscribe((event) => {
          if (event.player.id === player.id)
            events.push(`${event.button} ${event.newButtonState}`);
        });
        ctx.track(() => {
          world.afterEvents.playerButtonInput.unsubscribe(sub);
          void ctx.bot.setSneaking(false);
        });
        const heard = async (button: string, act: () => Promise<void>) => {
          events = [];
          await act();
          await assertEventually(() => events.length >= 2, {
            description: `both events of ${button}`,
          });
          assertEquals(
            events.join(),
            `${button} Pressed,${button} Released`,
            "events",
          );
        };

        await heard("Jump", () => ctx.bot.jump());
        await heard("Jump", () => ctx.bot.holdInput({ jump: true, ticks: 5 }));
        await heard("Sneak", async () => {
          await ctx.bot.setSneaking(true);
          await sleep(ticks(5));
          await ctx.bot.setSneaking(false);
        });
        await heard("Sneak", () =>
          ctx.bot.holdInput({ sneak: true, ticks: 5 }),
        );
      },
    },
  ],
});
