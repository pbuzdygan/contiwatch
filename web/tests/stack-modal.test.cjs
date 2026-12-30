const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../static/app.js"), "utf8");
const functions = [
  "showStackModalError", "clearStackModalError", "getComposeValue", "setComposeValue",
  "getEnvValue", "setEnvValue", "shouldSaveStackEnv", "setStackEditorView",
  "setStackModalLoading", "updateStackModalBusyState", "setStackModalOperation", "setStackApplyStatus", "updateStackApplyIcons", "refreshStackApplyStatus",
  "isRemoteStackTargetOffline", "refreshStackTargetAvailability", "runScopedRefresh",
  "updateStackEnvDeleteButton", "refreshStackHistoryControls", "stackHistoryEnabled", "toggleStackHistory", "toggleEditorWrap", "setStackHistory", "loadPreviousStackFile", "openStackModal", "getStackModalValues",
  "stackJobStageLabel", "readStoredStackJobs", "writeStoredStackJobs", "rememberStackJob", "waitForStackJob", "getStackModalChangedFields", "closeStackModal", "saveStackFromModal", "runStackActionFromModal",
  "stackHistoryToastActions", "formatStackHistoryEntry", "formatUpdateHistoryEntry", "operationHistoryOutcome",
].map((name) => {
  const start = source.search(new RegExp(`^(?:async )?function ${name}\\(`, "m"));
  assert.notEqual(start, -1, `Missing application function: ${name}`);
  const rest = source.slice(start + 1);
  const next = rest.search(/^(?:async )?function \w+\(/m);
  return source.slice(start, start + 1 + next);
}).join("\n");

function element() {
  const classes = new Set();
  const attributes = new Map();
  return {
    value: "", textContent: "", dataset: {}, disabled: false,
    classList: {
      add: (name) => classes.add(name), remove: (name) => classes.delete(name),
      contains: (name) => classes.has(name),
      toggle(name, enabled) { if (enabled) classes.add(name); else classes.delete(name); },
    },
    setAttribute: (name, value) => attributes.set(name, value),
    getAttribute: (name) => attributes.get(name) ?? null,
    contains: () => false,
    focus() { this.focused = true; },
  };
}

function fixture() {
  const requests = [];
  const storage = new Map();
  let persisted = { compose_yaml: "services:\n  app:\n    image: example:v1", env: "KEY=old", has_env: true };
  const context = {
    stackJobsStorageKey: "contiwatch_stack_jobs", activeStackJobPolls: new Set(),
    STACK_JOB_POLL_INTERVAL_MS: 1, STACK_JOB_MAX_POLL_FAILURES: 2,
    sessionStorage: {
      getItem: (key) => storage.get(key),
      setItem: (key, value) => storage.set(key, value),
      removeItem: (key) => storage.delete(key),
    },
    delay: async () => {},
    maybeWarnSlowStackJob() {},
    removeToast() {},
    document: { activeElement: null },
    window: { matchMedia: () => ({ matches: false }), setTimeout: (fn) => fn(), confirm: () => assert.fail("Unexpected confirmation") },
    containersSelectedScope: "local:test", editingStackName: "", stackEditorView: "split", stackEditorLastFile: "compose",
    cachedServerInfo: {}, AbortController,
    stackEnvExists: false, stackEnvDeletePending: false, stackEnvDeleteConfirming: false,
    stackModalLoading: false, stackModalSaving: false, stackModalLoadFailed: false, stackModalProjectConflict: "",
    stackModalActionInProgress: "", stackModalSavedValues: null, stackModalScope: "", stackFileApplyDetail: {}, stackHistoryDetail: {}, tooltipTarget: null,
    composeEditor: null, envEditor: null,
    isValidStackName: (name) => /^[A-Za-z0-9_-]+$/.test(name),
    showToast() {}, notify() {}, refreshStacks: async () => {},
    fetchJSON: async (url, options) => {
      requests.push(url);
      if (url.startsWith("/api/stacks/get")) return { ...persisted };
      if (url === "/api/stacks/validate") return { valid: true };
      if (url === "/api/stacks/save") {
        const body = JSON.parse(options.body);
        persisted = { compose_yaml: body.compose_yaml, env: body.env, has_env: body.use_env };
        return {};
      }
      throw new Error(`Unexpected request: ${url}`);
    },
    runStackAction: async (name, action) => { requests.push(action); return true; },
  };
  for (const name of [
    "stackModal", "stackModalTitle", "stackModalClose", "stackModalCancel", "stackModalSave",
    "stackModalSaveIcon", "stackModalComposeUp", "stackModalComposeDown", "stackModalRedeploy",
    "stackModalRestart", "stackNameRow", "stackNameInput", "stackComposeInput", "stackEnvInput",
    "stackEnvDeleteBtn", "stackModalErrorEl", "stackModalOperationEl", "stackComposeApplyStatus", "stackEnvApplyStatus", "stackViewSplitBtn",
    "stackComposeExpandBtn", "stackEnvExpandBtn", "stackKeepCompose", "stackKeepEnv",
    "stackRestoreCompose", "stackRestoreEnv", "stackHistoryComposeStatus", "stackHistoryEnvStatus",
    "stackEnvDeleteIcon", "stackEnvRemoval", "stackEnvUndo", "stackHistoryComposeSaved", "stackHistoryEnvSaved",
  ]) context[name] = element();
  vm.createContext(context);
  vm.runInContext(functions, context);
  return { context, requests, persisted: () => persisted };
}

test("New stack warns about every changed field and Cancel performs no save", async () => {
  const { context: c, requests } = fixture();
  await c.openStackModal();
  c.stackNameInput.value = "new_stack";
  c.stackComposeInput.value = "services: {}";
  c.stackEnvInput.value = "KEY=new";
  c.closeStackModal();
  assert.equal(c.stackModal.classList.contains("hidden"), false);
  assert.match(c.stackModalErrorEl.textContent, /Name, Compose \(docker-compose.yml\), \.env/);
  assert.match(c.stackModalErrorEl.textContent, /Save.*Cancel/);
  assert.equal(c.stackModalSave.focused, true);
  c.closeStackModal({ discardChanges: true });
  assert.equal(c.stackModal.classList.contains("hidden"), true);
  assert.deepEqual(requests, []);
  await c.openStackModal();
  assert.equal(c.stackNameInput.value, "");
  assert.equal(c.stackComposeInput.value, "");
  assert.equal(c.stackEnvInput.value, "");
});

for (const [field, label] of [["stackComposeInput", "Compose"], ["stackEnvInput", ".env"]]) {
  test(`Edit stack detects ${label}, allows reverting, and Cancel preserves saved data`, async () => {
    const { context: c, persisted } = fixture();
    await c.openStackModal("existing");
    const previous = { ...persisted() };
    const original = c[field].value;
    c[field].value += "\n# edited";
    c.closeStackModal();
    assert.ok(c.stackModalErrorEl.textContent.includes(label));
    assert.equal(c.stackModal.classList.contains("hidden"), false);
    c[field].value = original;
    assert.equal(c.getStackModalChangedFields().length, 0);
    c[field].value += "\n# edited";
    c.closeStackModal({ discardChanges: true });
    assert.deepEqual(persisted(), previous);
    await c.openStackModal("existing");
    assert.equal(c[field].value, original);
    c.closeStackModal();
    assert.equal(c.stackModal.classList.contains("hidden"), true);
  });
}

test("CodeMirror changes are detected through the live editor value", async () => {
  const { context: c } = fixture();
  await c.openStackModal("existing");
  c.composeEditor = { getValue: () => "services: {}" };
  c.closeStackModal();
  assert.match(c.stackModalErrorEl.textContent, /Compose/);
  assert.equal(c.stackModal.classList.contains("hidden"), false);
});

test("Pending deletion of an empty .env is dirty; undo restores clean state", async () => {
  const { context: c } = fixture();
  await c.openStackModal("existing");
  c.stackEnvInput.value = "";
  c.stackModalSavedValues = c.getStackModalValues();
  c.stackEnvDeletePending = true;
  assert.equal(c.getStackModalChangedFields().join(), ".env");
  c.stackEnvDeletePending = false;
  assert.equal(c.getStackModalChangedFields().length, 0);
});

test("Save persists edited contents and the toolbar save resets the dirty baseline", async () => {
  const { context: c, persisted } = fixture();
  await c.openStackModal("existing");
  c.stackComposeInput.value = "services:\n  app:\n    image: example:v2";
  c.stackEnvInput.value = "KEY=new";
  assert.equal(await c.saveStackFromModal({ closeOnSuccess: false }), true);
  assert.equal(persisted().env, "KEY=new");
  assert.match(persisted().compose_yaml, /example:v2/);
  assert.equal(c.stackModal.classList.contains("hidden"), false);
  assert.equal(c.getStackModalChangedFields().length, 0);
  c.stackEnvInput.value = "KEY=unsaved";
  c.closeStackModal({ discardChanges: true });
  await c.openStackModal("existing");
  assert.equal(c.stackEnvInput.value, "KEY=new");
  c.stackEnvInput.value = "KEY=final";
  assert.equal(await c.saveStackFromModal(), true);
  assert.equal(persisted().env, "KEY=final");
  assert.equal(c.stackModal.classList.contains("hidden"), true);
});

test("Saving .env deletion leaves a clean editor and removes the persisted file", async () => {
  const { context: c, persisted } = fixture();
  await c.openStackModal("existing");
  c.stackEnvDeletePending = true;
  assert.equal(await c.saveStackFromModal({ closeOnSuccess: false }), true);
  assert.equal(persisted().has_env, false);
  assert.equal(c.stackEnvInput.value, "");
  assert.equal(c.shouldSaveStackEnv(), false);
  assert.equal(c.getStackModalChangedFields().length, 0);
});

test("While saving, closing and duplicate saves are blocked; failed saves retain edits", async () => {
  const { context: c, persisted } = fixture();
  await c.openStackModal("existing");
  const previous = { ...persisted() };
  c.stackEnvInput.value = "KEY=new";
  let rejectSave;
  c.fetchJSON = async (url) => {
    if (url === "/api/stacks/validate") return { valid: true };
    return new Promise((resolve, reject) => { rejectSave = reject; });
  };
  const saving = c.saveStackFromModal();
  await Promise.resolve();
  assert.equal(c.stackModalCancel.disabled, true);
  assert.equal(c.stackEnvInput.disabled, true);
  c.closeStackModal({ discardChanges: true });
  assert.equal(c.stackModal.classList.contains("hidden"), false);
  assert.equal(await c.saveStackFromModal(), false);
  rejectSave(new Error("Save unavailable"));
  assert.equal(await saving, false);
  assert.equal(c.stackModalCancel.disabled, false);
  assert.equal(c.stackEnvInput.disabled, false);
  assert.equal(c.stackEnvInput.value, "KEY=new");
  assert.equal(c.getStackModalChangedFields().join(), ".env");
  assert.deepEqual(persisted(), previous);
  assert.equal(c.stackModalErrorEl.textContent, "Save unavailable");
});

for (const action of ["up", "down", "redeploy", "restart"]) {
  test(`${action} validates and saves before executing`, async () => {
    const { context: c, requests } = fixture();
    await c.openStackModal("existing");
    requests.length = 0;
    await c.runStackActionFromModal(action);
    assert.deepEqual(requests, ["/api/stacks/validate", "/api/stacks/save", action]);
    assert.equal(c.getStackModalChangedFields().length, 0);
  });
}

for (const failure of ["validation", "save"]) {
  test(`${failure} failure prevents the stack operation and keeps dirty data`, async () => {
    const { context: c } = fixture();
    await c.openStackModal("existing");
    c.stackEnvInput.value = "KEY=new";
    c.fetchJSON = async (url) => {
      if (failure === "validation") return { valid: false, error: "Invalid Compose" };
      if (url === "/api/stacks/validate") return { valid: true };
      throw new Error("Save unavailable");
    };
    c.runStackAction = async () => assert.fail("Action must not start");
    await c.runStackActionFromModal("up");
    assert.equal(c.stackModal.classList.contains("hidden"), false);
    assert.equal(c.getStackModalChangedFields().join(), ".env");
    assert.equal(c.stackModalSaving, false);
    assert.equal(c.stackModalActionInProgress, "");
  });
}

test("An operation failure does not undo its successful save", async () => {
  const { context: c, persisted } = fixture();
  await c.openStackModal("existing");
  c.stackEnvInput.value = "KEY=new";
  c.runStackAction = async () => false;
  await c.runStackActionFromModal("up");
  assert.equal(persisted().env, "KEY=new");
  assert.equal(c.getStackModalChangedFields().length, 0);
  assert.match(c.stackModalOperationEl.textContent, /Stack action failed/);
  c.closeStackModal({ discardChanges: true });
  assert.equal(persisted().env, "KEY=new");
});

test("Loading blocks dismissal, and a load failure allows closing without saving", async () => {
  const { context: c } = fixture();
  let rejectLoad;
  c.fetchJSON = () => new Promise((resolve, reject) => { rejectLoad = reject; });
  const loading = c.openStackModal("existing");
  assert.equal(c.stackModalClose.disabled, true);
  c.closeStackModal();
  assert.equal(c.stackModal.classList.contains("hidden"), false);
  rejectLoad(new Error("Load unavailable"));
  await loading;
  assert.equal(c.stackModalSave.disabled, true);
  assert.equal(c.stackModalClose.disabled, false);
  assert.equal(c.stackModalErrorEl.textContent, "Load unavailable");
  c.closeStackModal();
  assert.equal(c.stackModal.classList.contains("hidden"), true);
});

test("Redeploy shows image pulling and service startup in the editor", async () => {
  const { context: c } = fixture();
  await c.openStackModal("existing");
  c.runStackAction = async (_name, action, onProgress) => {
    onProgress({ action });
    assert.match(c.stackModalOperationEl.textContent, /Pulling images and redeploying/);
    onProgress({ action, stage: "pull" });
    assert.equal(c.stackModalOperationEl.textContent, "Pulling images");
    onProgress({ action, stage: "up" });
    assert.equal(c.stackModalOperationEl.textContent, "Images pulled · Starting services");
    return false;
  };
  await c.runStackActionFromModal("redeploy");
  assert.match(c.stackModalOperationEl.textContent, /Stack action failed · Images pulled · Starting services/);
});

test("Loading previous .env edits the draft without saving or deploying", async () => {
  const { context: c, requests, persisted } = fixture();
  await c.openStackModal("existing");
  c.setStackHistory({ history: {
    keep_env: true,
    env: { present: true, content: "KEY=previous" },
  } });
  c.stackModalSavedValues = c.getStackModalValues();
  requests.length = 0;
  c.loadPreviousStackFile("env");
  assert.deepEqual(requests, []);
  assert.equal(persisted().env, "KEY=old");
  assert.equal(c.getEnvValue(), "KEY=previous");
  assert.equal(c.getStackModalChangedFields().join(), ".env");
});

test("History switches are saved independently and mark the editor dirty", async () => {
  const { context: c } = fixture();
  await c.openStackModal("existing");
  c.toggleStackHistory(c.stackKeepEnv);
  assert.equal(c.stackKeepEnv.dataset.tooltip, "Disable .env version history");
  c.toggleStackHistory(c.stackKeepEnv);
  assert.equal(c.stackKeepEnv.dataset.tooltip, "Enable .env version history");
  assert.equal(c.getStackModalChangedFields().length, 0);
  c.toggleStackHistory(c.stackKeepEnv);
  assert.equal(c.getStackModalChangedFields().join(), ".env version history");
  c.fetchJSON = async (url, options) => {
    if (url === "/api/stacks/validate") return { valid: true };
    const body = JSON.parse(options.body);
    assert.equal(body.keep_previous_compose, false);
    assert.equal(body.keep_previous_env, true);
    return { history: { keep_compose: false, keep_env: true } };
  };
  assert.equal(await c.saveStackFromModal({ closeOnSuccess: false }), true);
  assert.equal(c.getStackModalChangedFields().length, 0);
});

test("Previous absence marks .env for removal on Save without clearing the draft", async () => {
  const { context: c, requests, persisted } = fixture();
  await c.openStackModal("existing");
  c.setStackHistory({ history: { keep_env: true, env: { present: false, content: "" } } });
  assert.equal(c.stackRestoreEnv.dataset.tooltip, "Use previous state: no .env file");
  requests.length = 0;
  c.loadPreviousStackFile("env");
  assert.deepEqual(requests, []);
  assert.equal(c.getEnvValue(), "KEY=old");
  assert.equal(c.shouldSaveStackEnv(), false);
  assert.equal(c.stackEnvRemoval.classList.contains("hidden"), false);
  assert.equal(c.stackEnvUndo.disabled, false);
  assert.equal(persisted().has_env, true);
});

test("Wrap icon keeps the action name as a tooltip and accessible label", () => {
  const { context: c } = fixture();
  const button = element();
  const values = [];
  const editor = { setLineWrapping: (value) => values.push(value) };
  c.toggleEditorWrap(editor, button);
  assert.equal(button.dataset.tooltip, "No wrap");
  assert.equal(button.getAttribute("aria-label"), "No wrap");
  c.toggleEditorWrap(editor, button);
  assert.equal(button.dataset.tooltip, "Wrap lines");
  assert.deepEqual(values, [true, false]);
});

test("History icon is focusable but cannot load a version when history is disabled or empty", async () => {
  const { context: c } = fixture();
  await c.openStackModal("existing");

  assert.equal(c.stackRestoreCompose.dataset.tooltip, "Version history is off");
  assert.equal(c.stackRestoreCompose.getAttribute("aria-disabled"), "true");
  assert.equal(c.stackRestoreCompose.disabled, false);

  c.toggleStackHistory(c.stackKeepCompose);
  assert.equal(c.stackRestoreCompose.dataset.tooltip, "No previous version yet");
  assert.equal(c.stackRestoreCompose.getAttribute("aria-disabled"), "true");
  c.loadPreviousStackFile("compose");
  assert.match(c.getComposeValue(), /example:v1/);
});

test("Loading history asks before replacing unsaved edits to the same file", async () => {
  const { context: c, requests } = fixture();
  await c.openStackModal("existing");
  c.setStackHistory({ history: {
    keep_env: true,
    env: { present: true, content: "KEY=previous" },
    keep_compose: true,
    compose: { present: true, content: "services: {}" },
  } });
  c.stackModalSavedValues = c.getStackModalValues();

  c.setEnvValue("KEY=draft");
  c.window.confirm = () => assert.fail("Changes to .env must not block loading Compose");
  c.loadPreviousStackFile("compose");
  assert.equal(c.getComposeValue(), "services: {}");
  assert.equal(c.getEnvValue(), "KEY=draft");

  requests.length = 0;
  let confirmations = 0;
  c.window.confirm = (message) => {
    assert.match(message, /unsaved changes in .env/);
    return ++confirmations === 2;
  };
  c.loadPreviousStackFile("env");
  assert.equal(c.getEnvValue(), "KEY=draft");
  c.loadPreviousStackFile("env");
  assert.equal(c.getEnvValue(), "KEY=previous");
  assert.equal(confirmations, 2);
  assert.deepEqual(requests, []);
});

test(".env removal switches from a trash icon to a confirm checkmark", async () => {
  const { context: c } = fixture();
  await c.openStackModal("existing");

  assert.equal(c.stackEnvDeleteBtn.dataset.tooltip, "Remove .env");
  assert(c.stackEnvDeleteIcon.classList.contains("icon-trash"));
  c.stackEnvDeleteConfirming = true;
  c.updateStackEnvDeleteButton();
  assert.equal(c.stackEnvDeleteBtn.getAttribute("aria-label"), "Confirm removal");
  assert(c.stackEnvDeleteBtn.classList.contains("is-confirming"));
  assert(c.stackEnvDeleteBtn.classList.contains("btn-danger"));
  assert(!c.stackEnvDeleteBtn.classList.contains("btn-danger-soft"));
  assert(!c.stackEnvDeleteBtn.classList.contains("secondary"));
  assert(c.stackEnvDeleteIcon.classList.contains("icon-check"));
  assert(!c.stackEnvDeleteIcon.classList.contains("icon-trash"));
});

test("A stored stack job can be watched by ID without starting the action again", async () => {
  const { context: c } = fixture();
  const reference = { id: "1".repeat(32), name: "app", action: "redeploy", scope: "local:test" };
  c.rememberStackJob(reference);
  const hits = [];
  c.fetchJSON = async (url, options) => {
    hits.push(url);
    assert.equal(options, undefined);
    return hits.length === 1
      ? { id: reference.id, status: "running", action: "redeploy", stage: "pull" }
      : { id: reference.id, status: "succeeded", action: "redeploy", stage: "up" };
  };
  const notices = [];
  c.notify = (notice) => notices.push(notice);
  const result = await c.waitForStackJob(c.readStoredStackJobs()[0]);
  assert.equal(result.status, "succeeded");
  assert.deepEqual(hits, Array(2).fill(`/api/stacks/jobs?id=${reference.id}`));
  assert.match(notices[0].message, /Pulling images/);
  assert.equal(c.readStoredStackJobs().length, 0);
});

test("An unknown job is unconfirmed and a PIN interruption retains the reference", async () => {
  const { context: c } = fixture();
  const reference = { id: "2".repeat(32), name: "app", action: "redeploy", scope: "remote:test" };
  c.rememberStackJob(reference);
  c.fetchJSON = async () => { throw Object.assign(new Error("PIN required"), { code: "pin_required" }); };
  await assert.rejects(c.waitForStackJob(reference), { code: "pin_required" });
  assert.equal(c.readStoredStackJobs().length, 1);
  c.fetchJSON = async () => { throw Object.assign(new Error("Not found"), { status: 404 }); };
  await assert.rejects(c.waitForStackJob(reference), { code: "stack_job_unconfirmed" });
  assert.equal(c.readStoredStackJobs().length, 0);
});

test("A recovered job with an unconfirmed outcome clears the stored reference", async () => {
  const { context: c } = fixture();
  const reference = { id: "5".repeat(32), name: "app", action: "redeploy", scope: "remote:test" };
  c.rememberStackJob(reference);
  c.fetchJSON = async () => ({ id: reference.id, status: "unconfirmed" });
  await assert.rejects(c.waitForStackJob(reference), { code: "stack_job_unconfirmed" });
  assert.equal(c.readStoredStackJobs().length, 0);
});

test("A completed apply job marks only the newer saved file as pending", async () => {
  const { context: c, persisted } = fixture();
  c.containersSelectedScope = "remote:test";
  await c.openStackModal("app");
  assert.equal(c.stackComposeApplyStatus.dataset.tooltip, "Apply status unknown");
  const reference = { id: "4".repeat(32), name: "app", action: "redeploy", scope: "remote:test" };
  c.fetchJSON = async (url) => {
    assert.equal(url, "/api/stacks/get?scope=remote%3Atest&name=app");
    return { ...persisted(), env: "KEY=newer", file_apply_status: { compose: "applied", env: "pending" } };
  };
  await c.waitForStackJob(reference, { id: reference.id, status: "succeeded" });
  assert.equal(c.stackComposeApplyStatus.dataset.state, "applied");
  assert.equal(c.stackEnvApplyStatus.dataset.state, "pending");
  assert.equal(c.stackComposeApplyStatus.dataset.tooltip, "Used in last successful deployment");
  assert.equal(c.stackEnvApplyStatus.dataset.tooltip, "Awaiting deployment");
  assert.equal(c.stackEnvApplyStatus.getAttribute("aria-label"), ".env: Awaiting deployment");
  assert.equal(c.stackEnvInput.value, "KEY=old");
  await assert.rejects(c.waitForStackJob(reference, { id: reference.id, status: "failed" }), /Stack action failed/);
  assert.equal(c.stackEnvApplyStatus.dataset.state, "pending");
  c.stackComposeInput.value += "\n# draft";
  c.updateStackApplyIcons();
  assert.equal(c.stackComposeApplyStatus.dataset.state, "draft");
  assert.equal(c.stackComposeApplyStatus.dataset.tooltip, "Unsaved changes");
  assert.equal(c.stackEnvApplyStatus.dataset.state, "pending");
});

test("A stack notification links to the operation shown in history", () => {
  const { context: c } = fixture();
  const id = "6".repeat(32);
  const [action] = c.stackHistoryToastActions(id);
  assert.equal(action.label, "Details");
  assert.equal(action.href, `#stack-operation=${id}`);
  assert.equal(c.stackHistoryToastActions("").length, 0);
  const entry = c.formatStackHistoryEntry({ id, scope: "remote:nas", name: "media", action: "redeploy", status: "failed", stage: "pull" });
  assert.equal(entry.id, id);
  assert.equal(entry.message, "remote:nas · media · Redeploy · Failed · Pulling images");
});

test("Update history displays the trigger, outcome and safe failure reason", () => {
  const { context: c } = fixture();
  const entry = c.formatUpdateHistoryEntry({
    id: "a".repeat(32), scope: "remote:nas", name: "media", trigger: "scheduled",
    status: "unconfirmed", stage: "Agent restart could not be verified",
  });
  assert.equal(entry.level, "warn");
  assert.equal(entry.message, "remote:nas · media · Scheduled scan · Result unconfirmed · Agent restart could not be verified");
});

test("A colliding stack can be edited but cannot run Compose", async () => {
  const { context: c } = fixture();
  c.fetchJSON = async () => ({ compose_yaml: "services: {}", project_conflict: "Compose project name conflict" });
  await c.openStackModal("Media");
  assert.equal(c.stackModalOperationEl.textContent, "Compose project name conflict");
  assert.equal(c.stackModalComposeUp.disabled, true);
  assert.equal(c.stackModalRedeploy.disabled, true);
  assert.equal(c.stackModalSave.disabled, false);
  c.runStackAction = () => assert.fail("Conflicting stack must not run Compose");
  await c.runStackActionFromModal("up");
});

test("New stack requires creation and switches to editing after a successful save", async () => {
  const { context: c } = fixture();
  await c.openStackModal();
  c.stackNameInput.value = "media";
  c.stackComposeInput.value = "services: {}";
  const writes = [];
  c.fetchJSON = async (url, options) => {
    if (url === "/api/stacks/validate") return { valid: true };
    const body = JSON.parse(options.body);
    writes.push(body.create_only);
    if (writes.length === 1) throw new Error("a stack with this name already exists on this server");
    return { history: {} };
  };
  assert.equal(await c.saveStackFromModal({ closeOnSuccess: false }), false);
  assert.equal(c.editingStackName, "");
  c.stackNameInput.value = "new-media";
  assert.equal(await c.saveStackFromModal({ closeOnSuccess: false }), true);
  assert.equal(c.editingStackName, "new-media");
  assert.equal(await c.saveStackFromModal({ closeOnSuccess: false }), true);
  assert.deepEqual(writes, [true, true, false]);
});

test("An offline remote stack can be saved but cannot submit Compose", async () => {
  const { context: c, requests } = fixture();
  c.containersSelectedScope = "remote:test";
  c.cachedServerInfo["remote:test"] = { status: "offline" };
  await c.openStackModal("media");
  assert.equal(c.stackModalComposeUp.disabled, true);
  assert.equal(c.stackModalSave.disabled, false);
  await c.runStackActionFromModal("up");
  assert(!requests.includes("up"));
  assert.equal(await c.saveStackFromModal({ closeOnSuccess: false }), true);
  c.cachedServerInfo["remote:test"].status = "online";
  c.refreshStackTargetAvailability();
  assert.equal(c.stackModalComposeUp.disabled, false);
});

test("Selecting another server aborts the old list request and starts immediately", async () => {
  const { context: c } = fixture();
  const state = {};
  const requests = [];
  let releaseOld;
  const load = (scope, signal) => {
    requests.push({ scope, signal });
    if (scope === "remote:offline") return new Promise((resolve) => { releaseOld = resolve; });
  };
  c.containersSelectedScope = "remote:offline";
  const old = c.runScopedRefresh(state, load);
  c.containersSelectedScope = "remote:online";
  await c.runScopedRefresh(state, load);
  assert.equal(requests[0].signal.aborted, true);
  assert.equal(requests[1].scope, "remote:online");
  releaseOld();
  await old;
});

test("Polling failures keep the job available for a later reconnect", async () => {
  const { context: c } = fixture();
  const reference = { id: "3".repeat(32), name: "app", action: "up", scope: "remote:test" };
  c.rememberStackJob(reference);
  c.fetchJSON = async () => { throw new Error("Network unavailable"); };
  await assert.rejects(c.waitForStackJob(reference), { code: "stack_job_unconfirmed" });
  assert.equal(c.readStoredStackJobs().length, 1);
});

test("Split and full-width controls keep the last expanded file", async () => {
  const { context: c } = fixture();
  await c.openStackModal("existing");

  assert.equal(c.stackModal.dataset.editorView, "split");
  assert.equal(c.stackViewSplitBtn.getAttribute("aria-pressed"), "true");
  assert.equal(c.stackEditorLastFile, "compose");

  c.setStackEditorView("env");
  assert.equal(c.stackEnvExpandBtn.getAttribute("aria-pressed"), "true");
  assert.equal(c.stackEnvExpandBtn.dataset.tooltip, "Return to split view");
  assert.equal(c.stackViewSplitBtn.dataset.tooltip, "Show both files");
  assert.equal(c.stackEditorLastFile, "env");

  c.setStackEditorView("split");
  assert.equal(c.stackEnvExpandBtn.dataset.tooltip, "Expand .env");
  assert.equal(c.stackViewSplitBtn.dataset.tooltip, "Show one file");
  assert.equal(c.stackEditorLastFile, "env");
});
