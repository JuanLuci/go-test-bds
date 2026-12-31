// A small add-on to test, with no test code in it. The tests are in
// scripts/e2e/exampleSuite.ts and reach it the way a player would.

import { ItemStack, system, world } from "@minecraft/server";
import { ActionFormData } from "@minecraft/server-ui";

const BLOCKS = ["example:chest", "example:furnace"];

/** Tag on players who have answered the first-use form. */
const WELCOMED_TAG = "example:welcomed";

const FUEL = "minecraft:coal";
const RECIPES = new Map([
  ["minecraft:raw_iron", "minecraft:iron_ingot"],
  ["minecraft:raw_gold", "minecraft:gold_ingot"],
]);

const INPUT_SLOT = 0;
const FUEL_SLOT = 1;
const OUTPUT_SLOT = 2;

/** Asks once per player. Closing the form is not an answer. */
async function welcome(player) {
  const response = await new ActionFormData()
    .title("Example add-on")
    .body("These blocks keep their items when you leave.")
    .button("Got it")
    .show(player);
  if (!response.canceled) player.addTag(WELCOMED_TAG);
}

world.beforeEvents.playerInteractWithBlock.subscribe((event) => {
  const { player, block } = event;
  if (!BLOCKS.includes(block.typeId) || player.hasTag(WELCOMED_TAG)) return;
  event.cancel = true;
  // Holding the button repeats the event.
  if (event.isFirstEvent) system.run(() => void welcome(player));
});

function takeOne(container, slot) {
  const item = container.getItem(slot);
  if (item.amount === 1) {
    container.setItem(slot, undefined);
    return;
  }
  item.amount--;
  container.setItem(slot, item);
}

/** Turns one input and one coal into one result, if there is room for it. */
function smeltOne(container) {
  const result = RECIPES.get(container.getItem(INPUT_SLOT)?.typeId);
  if (!result || container.getItem(FUEL_SLOT)?.typeId !== FUEL) return;

  const output = container.getItem(OUTPUT_SLOT);
  if (output) {
    if (output.typeId !== result || output.amount === output.maxAmount) return;
    output.amount++;
  }
  container.setItem(OUTPUT_SLOT, output ?? new ItemStack(result));
  takeOne(container, INPUT_SLOT);
  takeOne(container, FUEL_SLOT);
}

system.beforeEvents.startup.subscribe(({ blockComponentRegistry }) => {
  blockComponentRegistry.registerCustomComponent("example:smelt", {
    onTick({ block }) {
      const container = block.getComponent("minecraft:inventory")?.container;
      if (container) smeltOne(container);
    },
  });
});
