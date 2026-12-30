const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../static/app.js"), "utf8");
const functions = [
  "normalizeQuery", "serverScopeKey", "updateTargetAvailability", "updateQueueItemState", "operationHistoryOutcome",
].map((name) => {
  const match = source.match(new RegExp(`^function ${name}\\([\\s\\S]*?^}`, "m"));
  assert.ok(match, `Missing application function: ${name}`);
  return match[0];
}).join("\n");

test("Update queue distinguishes policy, stopped and paused containers, and offline observations", () => {
  const cachedServerInfo = { "remote:nas": { status: "offline" } };
  const ctx = vm.createContext({ cachedServerInfo });
  vm.runInContext(functions, ctx);
  const target = ctx.updateTargetAvailability({ local: false, server_name: "nas" }, {});
  const candidate = { running: true, update_available: true, policy: "notify_only" };
  assert.equal(target.stale, "Server is offline.");
  assert.equal(ctx.updateQueueItemState(candidate, target, false, false).state, "Held");

  cachedServerInfo["remote:nas"].status = "online";
  const online = ctx.updateTargetAvailability({ local: false, server_name: "nas" }, {});
  const held = ctx.updateTargetAvailability({ local: false, server_name: "nas" }, { maintenance: true });
  assert.equal(ctx.updateQueueItemState(candidate, held, false, false).reason, "Server is in maintenance.");
  assert.equal(ctx.updateQueueItemState(candidate, online, false, false).reason, "Waiting for a manual update.");
  assert.equal(ctx.updateQueueItemState({ ...candidate, policy: "update" }, online, false, false).state, "Pending");
  assert.equal(ctx.updateQueueItemState({ ...candidate, running: false }, online, false, false).state, "Held");
  assert.equal(ctx.updateQueueItemState({ ...candidate, running: false }, online, false, true).state, "Pending");
  assert.equal(ctx.updateQueueItemState({ ...candidate, paused: true }, online, false, true).state, "Held");
  assert.equal(ctx.updateQueueItemState({ ...candidate, policy: "skip" }, online, false, true).state, "Skipped");
  assert.equal(ctx.updateQueueItemState({ error: "skipped: digest unknown" }, online, false, true).state, "Skipped");
});

test("Update queue agrees with retained outcomes and omits healthy containers without attempts", () => {
  const ctx = vm.createContext({});
  vm.runInContext(functions, ctx);
  const candidate = { running: true, update_available: true };
  const target = { held: "" };
  const outcomes = [
    ["failed", "Failed"],
    ["unconfirmed", "Result unconfirmed"],
    ["running", "In progress"],
  ];
  for (const [status, state] of outcomes) {
    assert.equal(ctx.updateQueueItemState({ ...candidate, last_update_status: status }, target, false, false).state, state);
  }
  assert.equal(ctx.updateQueueItemState({ last_update_status: "succeeded", updated: true }, target, false, false).state, "Succeeded");
  assert.equal(ctx.updateQueueItemState({ running: true }, target, false, false), null);
});
