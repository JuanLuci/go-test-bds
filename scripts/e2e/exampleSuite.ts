import {
  type Block,
  type Container,
  ItemStack,
  type Vector3,
  world,
} from "@minecraft/server";
import {
  assert,
  assertDefined,
  assertEquals,
  assertEventually,
  assertThrows,
  type Bot,
  defineSuite,
  runAction,
  seconds,
  sleep,
  type TestContext,
  type TestSuite,
  ticks,
  waitFor,
} from "../index";

/** Set by the add-on once a player has answered its first-use form. */
const WELCOMED_TAG = "example:welcomed";

/**
 * Hotbar slot the bot holds in every test. After it moves part of the stack in
 * its hand, its own copy still has the old count, and BDS ignores a click made
 * with a stack that does not match.
 */
const EMPTY_SLOT = 8;

/** A slot the way `inventoryAction` names it. */
interface Slot {
  inventory: "inventory" | "container";
  index: number;
}
const own = (index: number): Slot => ({ inventory: "inventory", index });
const inBlock = (index: number): Slot => ({ inventory: "container", index });

let chest: Block;
let furnace: Block;
/** Where the bot stands, between the two. */
let stand: Vector3;

/** The server's side of a block's container. */
function containerOf(block: Block): Container {
  const container = block.getComponent("minecraft:inventory")?.container;
  assertDefined(container, `${block.typeId} should have a container`);
  return container;
}

/** The server's side of the bot's inventory. */
function inventoryOf(bot: Bot): Container {
  const container = bot.player.getComponent("minecraft:inventory")?.container;
  assertDefined(container, "player should have an inventory");
  return container;
}

/** Lists a container's filled slots, e.g. `0: 2 minecraft:coal`. */
function contents(container: Container): string {
  const slots: string[] = [];
  for (let slot = 0; slot < container.size; slot++) {
    const item = container.getItem(slot);
    if (item) slots.push(`${slot}: ${item.amount} ${item.typeId}`);
  }
  return slots.join(", ");
}

/** Gives the bot exactly these items, on the server and in its own copy. */
async function give(bot: Bot, items: [type: string, amount: number][]) {
  const inventory = inventoryOf(bot);
  inventory.clearAll();
  items.forEach(([type, amount], slot) =>
    inventory.setItem(slot, new ItemStack(type, amount)),
  );
  await bot.getInventory();
}

async function use(bot: Bot, block: Block): Promise<void> {
  await bot.lookAt(block.center());
  await bot.interactWithBlock(block.location);
}

async function close(bot: Bot): Promise<void> {
  await runAction(bot.player, "closeContainer", {});
}

/** Moves items, waiting first for the server to open the container. */
async function move(
  bot: Bot,
  count: number,
  source: Slot,
  destination: Slot,
): Promise<void> {
  await waitFor(
    async () => {
      try {
        await runAction(bot.player, "inventoryAction", {
          action: "move",
          count,
          source,
          destination,
        });
        return true;
      } catch (error) {
        // Nothing is sent until the container is open. A rejection is final.
        if (String(error).includes("unknown inventory")) return false;
        throw error;
      }
    },
    { timeoutMs: seconds(15), description: "the container to open" },
  );
}

/**
 * Puts the bot between the blocks and waits until it knows that it is there. A
 * bot that has just joined still thinks it is far above the world for a moment,
 * and aims from up there.
 */
async function standBetween(bot: Bot): Promise<void> {
  bot.player.teleport(stand);
  await assertEventually(
    async () => {
      const { position } = await bot.getState();
      return (
        Math.abs(position.x - stand.x) < 0.5 &&
        Math.abs(position.y - stand.y) < 0.5 &&
        Math.abs(position.z - stand.z) < 0.5
      );
    },
    { timeoutMs: seconds(15), description: "the bot to stand by the blocks" },
  );
}

/** Puts the two blocks beside the bot, on ground of its own. */
function build(ctx: TestContext): void {
  const { player } = ctx.bot;
  const { dimension } = player;
  const feet = {
    x: Math.floor(player.location.x),
    y: Math.floor(player.location.y),
    z: Math.floor(player.location.z),
  };
  const place = (x: number, y: number, type: string): Block => {
    const block = dimension.getBlock({
      x: feet.x + x,
      y: feet.y + y,
      z: feet.z,
    });
    assertDefined(block, "server should see the blocks around the bot");
    const terrain = block.permutation;
    ctx.track(() => {
      // Otherwise replacing the block drops its items on the bot.
      block.getComponent("minecraft:inventory")?.container?.clearAll();
      block.setPermutation(terrain);
    });
    block.setType(type);
    return block;
  };

  for (let x = -2; x <= 2; x++) {
    place(x, -1, "minecraft:stone");
    place(x, 0, "minecraft:air");
    place(x, 1, "minecraft:air");
  }
  chest = place(2, 0, "example:chest");
  furnace = place(-2, 0, "example:furnace");
  stand = { x: feet.x + 0.5, y: feet.y, z: feet.z + 0.5 };
}

/**
 * Tests the add-on in testdata/example-pack from outside: this pack only shares
 * a world with it. Item counts are read on the server.
 */
export const exampleSuite: TestSuite = defineSuite({
  name: "example add-on",
  timeoutMs: seconds(60),
  async setup(ctx) {
    build(ctx);
    await standBetween(ctx.bot);
    ctx.track(() => inventoryOf(ctx.bots[0]).clearAll());
    for (const { location, typeId } of [chest, furnace]) {
      await assertEventually(
        async () => (await ctx.bot.getBlock(location)).name === typeId,
        { timeoutMs: seconds(15), description: `${typeId} to reach the bot` },
      );
    }
  },
  async beforeEach(ctx) {
    containerOf(chest).clearAll();
    containerOf(furnace).clearAll();
    await ctx.bot.setHeldSlot(EMPTY_SLOT);
    ctx.bot.player.addTag(WELCOMED_TAG);
  },
  tests: [
    {
      name: "the first use shows a form instead of opening the chest",
      async run(ctx) {
        const { bot } = ctx;
        bot.player.removeTag(WELCOMED_TAG);

        await use(bot, chest);
        const form = await bot.waitForForm();
        assertEquals(form.title, "Example add-on", "form title");
        await bot.closeForm();

        // Closing it is not an answer, so the next use asks again.
        await use(bot, chest);
        await bot.waitForForm();
        assert(!bot.player.hasTag(WELCOMED_TAG), "closing the form counted");
        await bot.clickButton("Got it");
        await assertEventually(() => bot.player.hasTag(WELCOMED_TAG), {
          description: "the add-on to remember the answer",
        });
        await assertThrows(
          () => close(bot),
          "closing a chest that never opened",
        );
      },
    },
    {
      name: "the chest keeps what the bot puts in and gives it back",
      async run(ctx) {
        const { bot } = ctx;
        const stored = containerOf(chest);
        const inventory = inventoryOf(bot);
        await give(bot, [["minecraft:diamond", 5]]);

        await use(bot, chest);
        await move(bot, 3, own(0), inBlock(26));
        assertEquals(contents(stored), "26: 3 minecraft:diamond", "chest");
        assertEquals(contents(inventory), "0: 2 minecraft:diamond", "bot");
        await ctx.screenshot("example-chest");
        await close(bot);

        await use(bot, chest);
        await move(bot, 3, inBlock(26), own(10));
        await close(bot);
        assertEquals(contents(stored), "", "chest");
        assertEquals(
          contents(inventory),
          "0: 2 minecraft:diamond, 10: 3 minecraft:diamond",
          "bot",
        );
      },
    },
    {
      name: "the furnace smelts what the bot puts in",
      async run(ctx) {
        const { bot } = ctx;
        const slots = containerOf(furnace);
        const inventory = inventoryOf(bot);
        await give(bot, [
          ["minecraft:raw_iron", 3],
          ["minecraft:coal", 4],
        ]);

        await use(bot, furnace);
        await move(bot, 3, own(0), inBlock(0));
        await move(bot, 4, own(1), inBlock(1));
        assertEquals(contents(inventory), "", "bot after loading");
        const smelted = "1: 1 minecraft:coal, 2: 3 minecraft:iron_ingot";
        await waitFor(() => contents(slots) === smelted, {
          timeoutMs: seconds(15),
          description: `the furnace to hold ${smelted}`,
        });
        // The add-on filled the result slot while the bot had the furnace open,
        // and the server only sends that change at the end of the tick.
        await sleep(ticks(5));
        await move(bot, 3, inBlock(2), own(10));
        await close(bot);
        assertEquals(contents(slots), "1: 1 minecraft:coal", "furnace");
        assertEquals(contents(inventory), "10: 3 minecraft:iron_ingot", "bot");
      },
    },
    {
      // Last: the bot that comes back is a new player to the server.
      name: "leaving with the chest open loses and copies nothing",
      timeoutMs: seconds(100),
      async run(ctx) {
        await give(ctx.bot, [["minecraft:emerald", 5]]);
        await use(ctx.bot, chest);
        await move(ctx.bot, 2, own(0), inBlock(4));

        // What the bot leaves with. It is not checked after the return, because
        // BDS takes a bot that reconnects for a new player.
        let taken = "";
        const leaving = world.beforeEvents.playerLeave.subscribe(
          ({ player }) => {
            const items = player.getComponent("minecraft:inventory")?.container;
            if (player.name === ctx.bot.name && items) taken = contents(items);
          },
        );
        ctx.track(() => world.beforeEvents.playerLeave.unsubscribe(leaving));
        const returned = await ctx.bot.rejoin({
          leaveTimeoutMs: seconds(30),
          joinTimeoutMs: seconds(45),
        });
        ctx.bots[0] = returned;
        await standBetween(returned);
        assertEquals(taken, "0: 3 minecraft:emerald", "bot on leaving");
        const stored = containerOf(chest);
        assertEquals(contents(stored), "4: 2 minecraft:emerald", "chest");

        returned.player.addTag(WELCOMED_TAG);
        await returned.setHeldSlot(EMPTY_SLOT);
        await give(returned, []);
        await use(returned, chest);
        await move(returned, 2, inBlock(4), own(10));
        await close(returned);
        assertEquals(contents(stored), "", "chest after coming back");
        assertEquals(
          contents(inventoryOf(returned)),
          "10: 2 minecraft:emerald",
          "bot after coming back",
        );
      },
    },
  ],
});
