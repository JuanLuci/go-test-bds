// Measures which part of every vanilla block a ray can hit, for
// gotestbds/world/outlines.json. AGENTS.md says how to run it.
import {
  BlockPermutation,
  BlockStates,
  BlockTypes,
  system,
  world,
} from "@minecraft/server";

// Where the blocks are placed. cmd/outlines knows these places too: it works out
// from them how far the place moves a plant.
const PLACES = [
  [20, 200, 20],
  [23, 200, 26],
  [17, 201, 31],
];
const GRID = 8;

const wait = (ticks) => new Promise((done) => system.runTimeout(done, ticks));
const log = (text) => console.warn(`OUTLINES ${text}`);
const round = (n) => Math.round(n * 1e4) / 1e4;

let dimension;
const blockAt = ([x, y, z]) => dimension.getBlock({ x, y, z });

/**
 * Shoots a ray along an axis at a block, from its high or its low side and
 * through u and v on the other two axes. Returns where on the axis it hits.
 */
function shoot(place, axis, high, u, v) {
  const from = [0, 0, 0];
  const direction = [0, 0, 0];
  from[axis] = place[axis] + (high ? 1.5 : -0.5);
  from[(axis + 1) % 3] = place[(axis + 1) % 3] + u;
  from[(axis + 2) % 3] = place[(axis + 2) % 3] + v;
  direction[axis] = high ? -1 : 1;
  const vector = ([x, y, z]) => ({ x, y, z });
  const hit = dimension.getBlockFromRay(vector(from), vector(direction), {
    includePassableBlocks: true,
    includeLiquidBlocks: false,
    maxDistance: 2,
  });
  if (!hit) return undefined;
  const { x, y, z } = hit.block;
  if (x !== place[0] || y !== place[1] || z !== place[2]) return undefined;
  return [hit.faceLocation.x, hit.faceLocation.y, hit.faceLocation.z][axis];
}

/** Returns the box around everything that rays hit, and whether that is all of it. */
function measure(place) {
  const low = [9, 9, 9];
  const high = [-9, -9, -9];
  const rays = [];
  let inside;
  const add = (axis, u, v) => {
    let top = shoot(place, axis, true, u, v);
    const bottom = shoot(place, axis, false, u, v);
    if (top === undefined || bottom === undefined) return undefined;
    // faceLocation is only the fraction: 1 comes as 0, and 1.1 as 0.1.
    if (top <= bottom) top += 1;
    high[axis] = Math.max(high[axis], top);
    low[axis] = Math.min(low[axis], bottom);
    return (top + bottom) / 2;
  };
  for (let axis = 0; axis < 3; axis++)
    for (let i = 0; i < GRID; i++)
      for (let j = 0; j < GRID; j++) {
        const u = (i + 0.5) / GRID + 0.003;
        const v = (j + 0.5) / GRID + 0.003;
        const middle = add(axis, u, v);
        rays.push([axis, u, v, middle !== undefined]);
        if (middle === undefined || inside) continue;
        inside = [0, 0, 0];
        inside[axis] = middle;
        inside[(axis + 1) % 3] = u;
        inside[(axis + 2) % 3] = v;
        for (const other of [(axis + 1) % 3, (axis + 2) % 3])
          add(other, inside[(other + 1) % 3], inside[(other + 2) % 3]);
      }
  if (!inside) return "none";
  // -0.1 comes as 0.1. A ray below 0.1 tells the two apart.
  for (let axis = 0; axis < 3; axis++) {
    if (low[axis] <= 0.001) continue;
    const other = (axis + 1) % 3;
    const point = [...inside];
    point[axis] = low[axis] / 2;
    if (
      shoot(
        place,
        other,
        true,
        point[(other + 1) % 3],
        point[(other + 2) % 3],
      ) !== undefined
    )
      low[axis] = -low[axis];
  }
  const within = (axis, n) => n > low[axis] && n < high[axis];
  const whole = rays.every(
    ([axis, u, v, hit]) =>
      (within((axis + 1) % 3, u) && within((axis + 2) % 3, v)) === hit,
  );
  return [...low, ...high].map(round).join() + (whole ? "" : " parts");
}

/** Returns every permutation of a block. */
function permutations(id) {
  let states = [{}];
  for (const name of Object.keys(BlockPermutation.resolve(id).getAllStates())) {
    const values = BlockStates.get(name)?.validValues ?? [];
    states = states.flatMap((s) => values.map((v) => ({ ...s, [name]: v })));
  }
  return states.flatMap((s) => {
    try {
      return [BlockPermutation.resolve(id, s)];
    } catch {
      return [];
    }
  });
}

async function main(start) {
  const [player] = world.getAllPlayers();
  dimension = player.dimension;
  player.teleport({ x: 20.5, y: 210, z: 20.5 });
  await wait(60);
  const types = BlockTypes.getAll();
  for (let index = start; index < types.length; index++) {
    const { id } = types[index];
    if (!id.startsWith("minecraft:") || /element_|hard_/.test(id)) continue;
    log(`INDEX ${index} ${id}`);
    await wait(1);
    let since = Date.now();
    const boxes = {};
    const all = permutations(id);
    for (const permutation of all) {
      if (Date.now() - since > 60) {
        blockAt(PLACES[0]).setType("minecraft:air");
        await wait(1);
        since = Date.now();
      }
      blockAt(PLACES[0]).setPermutation(permutation);
      // The game turns some old states into another block.
      if (blockAt(PLACES[0]).typeId !== id) continue;
      (boxes[measure(PLACES[0])] ??= []).push(permutation.getAllStates());
    }
    const places = PLACES.map((place) => {
      blockAt(place).setPermutation(all[0]);
      const box = measure(place);
      blockAt(place).setType("minecraft:air");
      return box;
    });
    log(`BLOCK ${JSON.stringify({ id, places, boxes })}`);
  }
  log("DONE");
}

system.afterEvents.scriptEventReceive.subscribe(
  ({ message }) => {
    main(Number(message) || 0).catch((error) => log(`FAILED ${error}`));
  },
  { namespaces: ["outlines"] },
);
