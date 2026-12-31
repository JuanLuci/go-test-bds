import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it } from "node:test";
import type { Player } from "@minecraft/server";
import {
  cancelAllInstructions,
  InstructionError,
  runAction,
} from "../../client";
import { Bot } from "../../bot";
import { INSTRUCTION_PREFIX, msToTicks, STATUS_PREFIX } from "../../protocol";
import {
  addOnlinePlayer,
  advanceTicks,
  clearOnlinePlayers,
  createFakePlayer,
  dispatchChatSend,
  driveUntil,
  type FakePlayer,
  resetFakeSystem,
  system,
  world,
} from "../fixtures/minecraftServer";

/**
 * Replies to the latest instruction the fake bot recorded.
 *
 * @param bot The fake bot that received the instruction.
 * @param status Status kind to report.
 * @param extras Optional id override, message, or data.
 */
function replyToLatest(
  bot: FakePlayer,
  status: "success" | "error",
  extras: { id?: string; message?: string; data?: unknown } = {},
): void {
  const raw = bot.messages[bot.messages.length - 1];
  assert.ok(raw, "expected an instruction to have been sent");
  const request = JSON.parse(raw.slice(INSTRUCTION_PREFIX.length)) as {
    id: string;
  };
  dispatchChatSend(
    bot,
    STATUS_PREFIX +
      JSON.stringify({
        id: extras.id ?? request.id,
        status,
        message: extras.message,
        data: extras.data,
      }),
  );
}

/**
 * Answers every `getState` a bot is sent, a tick later.
 *
 * @param bot The fake bot to answer for.
 * @param heights Height to report each time; the last one repeats.
 * @returns The heights reported so far.
 */
function reportHeights(bot: FakePlayer, ...heights: number[]): number[] {
  const reported: number[] = [];
  const { x, z } = bot.location;
  bot.sendMessage = (raw) => {
    const { id, action } = JSON.parse(raw.slice(INSTRUCTION_PREFIX.length)) as {
      id: string;
      action: string;
    };
    assert.equal(action, "getState");
    const y = heights[Math.min(reported.length, heights.length - 1)];
    reported.push(y);
    const data = { position: { x, y, z } };
    system.run(() => {
      dispatchChatSend(
        bot,
        STATUS_PREFIX + JSON.stringify({ id, status: "success", data }),
      );
    });
  };
  return reported;
}

describe("client", () => {
  let bot: FakePlayer;

  beforeEach(() => {
    resetFakeSystem();
    cancelAllInstructions("test reset");
    bot = createFakePlayer("Alpha");
    bot.messages.length = 0;
  });

  afterEach(() => {
    clearOnlinePlayers();
    cancelAllInstructions("test teardown");
    resetFakeSystem();
  });

  it("records an entire rejoin between two polls and releases both subscriptions", async () => {
    const original = new Bot(bot as unknown as Player);
    const other = createFakePlayer("Other");
    const returned = createFakePlayer(bot.name, bot.id);
    returned.location.y = 66;
    // The height BDS gives a newcomer first, then its eyes, then its feet.
    const reported = reportHeights(returned, 32769.62, 67.62, 66);
    const { playerLeave, playerSpawn } = world.afterEvents;
    const result = original.rejoin();
    replyToLatest(bot, "success");
    playerLeave.dispatch({ playerId: other.id, playerName: other.name });
    playerSpawn.dispatch({ player: returned, initialSpawn: true });
    playerLeave.dispatch({ playerId: bot.id, playerName: bot.name });
    playerSpawn.dispatch({ player: other, initialSpawn: true });
    playerSpawn.dispatch({ player: bot, initialSpawn: false });
    playerSpawn.dispatch({ player: returned, initialSpawn: true });
    const fresh = await driveUntil(result, 60);
    assert.equal(fresh.player, returned);
    assert.deepEqual(reported, [32769.62, 67.62, 66]);
    assert.equal(playerSpawn.size, 0);
    assert.equal(playerLeave.size, 0);
  });

  it("joins only once the bot and the server agree on its position", async () => {
    addOnlinePlayer(bot);
    bot.location.y = 66;
    const reported = reportHeights(bot, 32769.62, 66);
    const joined = await driveUntil(Bot.waitForJoin(bot.name), 30);
    assert.equal(joined.player, bot);
    assert.deepEqual(reported, [32769.62, 66]);
  });

  it("says so when a bot that joined never gets its position right", async () => {
    addOnlinePlayer(bot);
    reportHeights(bot, 32769.62);
    const result = Bot.waitForJoin(bot.name, { timeoutMs: 1000 });
    await assert.rejects(driveUntil(result, 60), /where the server has it/);
  });

  it("rejects a respawn or another client's join and cleans up on timeout", async () => {
    const result = new Bot(bot as unknown as Player).rejoin({
      joinTimeoutMs: 250,
    });
    replyToLatest(bot, "success");
    const { playerLeave, playerSpawn } = world.afterEvents;
    playerSpawn.dispatch({ player: bot, initialSpawn: true });
    playerLeave.dispatch({ playerId: bot.id, playerName: bot.name });
    playerSpawn.dispatch({ player: bot, initialSpawn: false });
    playerSpawn.dispatch({
      player: createFakePlayer("Other"),
      initialSpawn: true,
    });
    await assert.rejects(driveUntil(result, 50), /replacement initial spawn/);
    assert.equal(playerSpawn.size, 0);
    assert.equal(playerLeave.size, 0);
  });

  it("does not time out again after an instruction cannot be sent", async () => {
    const disconnected = new Error("invalid player after rejoin");
    const stale = {
      ...bot,
      sendMessage() {
        throw disconnected;
      },
    };
    const live = runAction(bot as unknown as Player, "chat", {
      message: "active",
    });
    await assert.rejects(
      runAction(stale as unknown as Player, "pullArtifacts", {}),
      (error) => error === disconnected,
    );
    replyToLatest(bot, "success");
    assert.equal((await live).status, "success");
    advanceTicks(msToTicks(20_000) + 11);
    await new Promise<void>((resolve) => setImmediate(resolve));
  });

  it("resolves concurrent in-flight requests by id", async () => {
    const first = runAction(bot as unknown as Player, "chat", {
      message: "one",
    });
    const second = runAction(bot as unknown as Player, "chat", {
      message: "two",
    });

    assert.equal(bot.messages.length, 2);
    const id1 = JSON.parse(bot.messages[0].slice(INSTRUCTION_PREFIX.length))
      .id as string;
    const id2 = JSON.parse(bot.messages[1].slice(INSTRUCTION_PREFIX.length))
      .id as string;
    assert.notEqual(id1, id2);

    // Reply out of order: second first, then first.
    dispatchChatSend(
      bot,
      STATUS_PREFIX +
        JSON.stringify({ id: id2, status: "success", data: { n: 2 } }),
    );
    dispatchChatSend(
      bot,
      STATUS_PREFIX +
        JSON.stringify({ id: id1, status: "success", data: { n: 1 } }),
    );

    const [a, b] = await Promise.all([first, second]);
    assert.deepEqual(a.data, { n: 1 });
    assert.deepEqual(b.data, { n: 2 });
  });

  it("ignores a STATUS reply whose id belongs to a different request", async () => {
    const pending = runAction(bot as unknown as Player, "chat", {
      message: "stay",
    });
    const realId = JSON.parse(bot.messages[0].slice(INSTRUCTION_PREFIX.length))
      .id as string;

    dispatchChatSend(
      bot,
      STATUS_PREFIX +
        JSON.stringify({ id: "not-the-right-id", status: "success" }),
    );

    // Still pending — a wrong-id success must not settle it.
    let settled = false;
    void pending.then(
      () => {
        settled = true;
      },
      () => {
        settled = true;
      },
    );
    await Promise.resolve();
    assert.equal(settled, false);

    dispatchChatSend(
      bot,
      STATUS_PREFIX + JSON.stringify({ id: realId, status: "success" }),
    );
    const envelope = await pending;
    assert.equal(envelope.status, "success");
    assert.equal(settled, true);
  });

  it("rejects when the bot reports an error status", async () => {
    const pending = runAction(bot as unknown as Player, "jump", {});
    replyToLatest(bot, "error", { message: "cannot jump here" });

    await assert.rejects(pending, (error: unknown) => {
      assert.ok(error instanceof InstructionError);
      assert.equal(error.action, "jump");
      assert.equal(error.status, "error");
      assert.match(error.message, /cannot jump here/);
      return true;
    });
  });

  it("rejects with a useful timeout when the bot never replies", async () => {
    const timeoutMs = 1000;
    const pending = runAction(
      bot as unknown as Player,
      "chat",
      { message: "ghost" },
      { timeoutMs },
    );

    // Addon-side deadline is bot timeout + 10 tick grace (see client.ts).
    const ticksNeeded = msToTicks(timeoutMs) + 10;
    await assert.rejects(
      driveUntil(pending, ticksNeeded + 5),
      (error: unknown) => {
        assert.ok(error instanceof InstructionError);
        assert.equal(error.status, "timeout");
        assert.match(error.message, /did not report a status within 1000ms/);
        return true;
      },
    );
  });

  it("cancels the chat event for STATUS replies", () => {
    // Ensure the shared listener is installed.
    void runAction(bot as unknown as Player, "chat", { message: "ping" });
    const requestId = JSON.parse(
      bot.messages[0].slice(INSTRUCTION_PREFIX.length),
    ).id as string;
    const event = dispatchChatSend(
      bot,
      STATUS_PREFIX + JSON.stringify({ id: requestId, status: "success" }),
    );
    assert.equal(event.cancel, true);
  });
});
