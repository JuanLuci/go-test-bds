import {
  type Block,
  type Container,
  type Entity,
  ItemStack,
  system,
  type Vector3,
} from "@minecraft/server";
import {
  assertDefined,
  assertEquals,
  assertEventually,
  Bot,
  defineSuite,
  runAction,
  runSuites,
} from "go-test-bds";

// A block of the add-on, and the title of the form it opens on first use.
const BLOCK = "example:chest";
const FORM_TITLE = "Example add-on";
const FORM_BUTTON = "Got it";

/** Where the setup puts the block. */
let spot: Vector3;

/** Uses the block the way a player does. */
async function use(bot: Bot): Promise<void> {
  // The server ignores a click on a block that the bot does not look at.
  await bot.lookAt({ x: spot.x + 0.5, y: spot.y + 0.5, z: spot.z + 0.5 });
  await bot.interactWithBlock(spot);
}

/** The items of a block or a player, as the server has them. */
function itemsOf(owner: Block | Entity | undefined): Container {
  const container = owner?.getComponent("minecraft:inventory")?.container;
  assertDefined(container, "the server should see its items");
  return container;
}

const suite = defineSuite({
  name: "my add-on",
  // Every run has a new world, so the tests bring their own ground.
  async setup({ bot }) {
    const { dimension, location } = bot.player;
    const [x, y, z] = [Math.floor(location.x), 200, Math.floor(location.z)];
    for (let dx = -2; dx <= 2; dx++) {
      for (let dz = -2; dz <= 2; dz++) {
        dimension.setBlockType(
          { x: x + dx, y: y - 1, z: z + dz },
          "minecraft:stone",
        );
      }
    }
    bot.player.teleport({ x: x + 0.5, y, z: z + 0.5 });
    await assertEventually(
      async () => Math.abs((await bot.getState()).position.y - y) < 0.1,
      { description: "the bot to stand on its platform" },
    );
    spot = { x: x + 2, y, z };
    dimension.setBlockType(spot, BLOCK);
  },
  tests: [
    {
      name: "the block reaches the player",
      async run({ bot }) {
        await assertEventually(
          async () => (await bot.getBlock(spot)).name === BLOCK,
          { description: `the bot to see ${BLOCK}` },
        );
      },
    },
    {
      name: "using the block opens its form",
      async run({ bot }) {
        await use(bot);
        const form = await bot.waitForForm();
        assertEquals(form.title, FORM_TITLE, "form title");
        await bot.clickButton(FORM_BUTTON);
      },
    },
    {
      name: "the block keeps what the player puts in",
      async run(ctx) {
        const { bot } = ctx;
        itemsOf(bot.player).setItem(0, new ItemStack("minecraft:diamond", 5));
        await bot.getInventory(); // Tells the bot about items a script gave it.

        await use(bot);
        await assertEventually(
          async () => ((await bot.getContainer())?.slots ?? 0) > 0,
          { description: "the block to open" },
        );
        await runAction(bot.player, "inventoryAction", {
          action: "move",
          count: 3,
          source: { inventory: "inventory", index: 0 },
          destination: { inventory: "container", index: 0 },
        });
        await runAction(bot.player, "closeContainer", {});

        // Ask the server, not the bot.
        const stored = itemsOf(bot.player.dimension.getBlock(spot)).getItem(0);
        assertEquals(stored?.typeId, "minecraft:diamond", "stored item");
        assertEquals(stored?.amount, 3, "stored amount");

        // Does nothing without --viewer. The camera is behind the bot, which
        // hides what it looks at, so look past the block.
        await bot.lookAt({ x: spot.x + 0.5, y: spot.y, z: spot.z + 2.5 });
        await ctx.screenshot("stored");
      },
    },
  ],
});

system.afterEvents.scriptEventReceive.subscribe(
  () => {
    Bot.waitForJoin("TestBot")
      .then((bot) => runSuites([suite], { bots: [bot] }))
      .catch((error) => console.error(`[tests] aborted: ${error}`));
  },
  { namespaces: ["mytests"] },
);
