import { afterEach, beforeEach, expect, mock, test } from "bun:test";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

// Model only the agent registration APIs. Execute the shipped extensions and
// their CLI calls unchanged, against a controllable executable boundary.
mock.module("typebox", () => ({
  Type: new Proxy({}, { get: () => (...args: unknown[]) => ({ args }) }),
}));
mock.module("@opencode/plugin", () => ({
  Plugin: { define: (plugin: unknown) => plugin },
}));
const { default: installPi } = await import("../scripts/pi/extensions/mnemo.ts");
const { default: openCode } = await import("../scripts/opencode/plugins/mnemo.ts");

// PATH is configured before the Bun process starts. Refuse to run against an
// installed Mnemo or accidentally pass negative tests because no binary exists.
const fixtureBinary = join(import.meta.dir, "fixtures", "agent-integrations", "mnemo");
if (Bun.which("mnemo") !== fixtureBinary) {
  throw new Error("use the test fixture executable on PATH before starting Bun");
}

const validMap = JSON.stringify({ agent: "pi", events: [
  { native_type: "session_start", mnemo_type: "execution.started", payload_context: "directory" },
  { native_type: "session_compact", mnemo_type: "session.compacted" },
  { native_type: "session_shutdown", mnemo_type: "execution.closed" },
] });
// Bun subprocesses can retain the startup environment. Keep the fixture's
// mutable inputs in files instead of changing process.env between calls.
const stateDir = process.env.MNEMO_TEST_STATE_DIR;
if (!stateDir) throw new Error("MNEMO_TEST_STATE_DIR must identify an isolated test directory");
const log = join(stateDir, "calls");
let directory: string;
function setFixture(name: "map" | "project" | "failure", value: string) {
  writeFileSync(join(stateDir!, name), value);
}
beforeEach(() => {
  directory = mkdtempSync(join(stateDir, "workspace-"));
  writeFileSync(log, "");
  setFixture("map", validMap);
  setFixture("project", "active");
  setFixture("failure", "");
});
afterEach(() => {
  rmSync(directory, { recursive: true, force: true });
});

function piFixture() {
  const handlers = new Map<string, Function>();
  const tools: unknown[] = [];
  const notifications: string[] = [];
  const api = {
    registerTool: (tool: unknown) => tools.push(tool),
    on: (name: string, handler: Function) => handlers.set(name, handler),
    exec: async (name: string, args: string[], options: { cwd: string }) => {
      const result = Bun.spawnSync([name, ...args], { cwd: options.cwd });
      return { code: result.exitCode, stdout: result.stdout.toString(), stderr: result.stderr.toString() };
    },
  };
  const ctx = {
    cwd: directory,
    hasUI: true,
    sessionManager: { getSessionId: () => "native-1" },
    ui: { notify: (message: string) => notifications.push(message) },
  };
  return { api, handlers, tools, notifications, ctx };
}

test("Pi refuses missing, malformed, empty and duplicate event mappings before registration", () => {
  for (const value of ["not json", "null", '{"agent":"pi","events":[]}', '{"agent":"opencode","events":[{}]}',
    '{"agent":"pi","events":[{"native_type":"session_start"}]}',
    '{"agent":"pi","events":[{"native_type":"session_start","mnemo_type":"execution.started"},{"native_type":"session_start","mnemo_type":"execution.started"}]}']) {
    setFixture("map", value);
    const fixture = piFixture();
    expect(() => installPi(fixture.api as any)).toThrow(/event map/);
    expect(fixture.tools).toHaveLength(0);
    expect(fixture.handlers.size).toBe(0);
  }
  setFixture("failure", "map");
  const fixture = piFixture();
  expect(() => installPi(fixture.api as any)).toThrow(/could not be loaded/);
  expect(fixture.tools).toHaveLength(0);
});

test("Pi distinguishes inactive workspace, marker errors and failed publication", async () => {
  const f = piFixture();
  installPi(f.api as any);
  expect(f.tools.length).toBeGreaterThan(0);
  const event = f.handlers.get("session_start")!;
  setFixture("project", "inactive");
  await event({}, f.ctx);
  expect(f.notifications).toHaveLength(0);
  expect(await Bun.file(log).text()).toBe("");
  setFixture("project", "invalid");
  await event({}, f.ctx);
  expect(f.notifications.join(" ")).toContain("mnemo doctor");
  expect(await Bun.file(log).text()).toBe("");
  setFixture("project", "active");
  setFixture("failure", "publish");
  await event({}, f.ctx);
  expect(f.notifications).toHaveLength(2);
  expect(f.notifications[1]).toContain("delivery is not confirmed");
  expect(f.notifications.join(" ")).not.toContain("PRIVATE-ERROR");
  expect(await Bun.file(log).text()).toBe("publish\n");
  setFixture("failure", "");
  await event({}, f.ctx);
  expect(f.notifications).toHaveLength(2);
  expect(await Bun.file(log).text()).toBe("publish\npublish\n");
});

async function openCodeFixture() {
  const handlers = new Map<string, Function>();
  await (openCode as any).setup({ location: { directory }, session: {
    hook: async (name: string, handler: Function) => handlers.set(name, handler),
  } });
  return handlers;
}
function event() {
  return { sessionID: "native-1", system: [] as { type: string; text: string }[] };
}
function output(e: ReturnType<typeof event>) {
  return e.system.map(part => part.text).join("\n");
}

test("OpenCode leaves inactive projects inactive and rejects invalid markers", async () => {
  setFixture("project", "inactive");
  expect((await openCodeFixture()).size).toBe(0);
  setFixture("project", "invalid");
  await expect(openCodeFixture()).rejects.toThrow(/project resolver failed/);
});

test("OpenCode does not claim successful context after failed publication or retrieval", async () => {
  for (const failure of ["publish", "context"]) {
    setFixture("failure", failure);
    const handlers = await openCodeFixture();
    const e = event();
    await handlers.get("context")!(e);
    expect(output(e)).toContain("mnemo doctor");
    expect(output(e)).not.toContain("Memory context retrieved");
    expect(output(e)).not.toContain("PARTIAL");
    expect(output(e)).not.toContain("PRIVATE-ERROR");
  }
});

test("OpenCode invalidates stale context after compaction failure without replaying start", async () => {
  const handlers = await openCodeFixture();
  const first = event();
  await handlers.get("context")!(first);
  expect(output(first)).toContain("probe context");
  setFixture("failure", "publish");
  const compact = event();
  await handlers.get("compaction")!(compact);
  expect(output(compact)).toContain("delivery is not confirmed");
  expect(output(compact)).not.toContain("probe context");
  setFixture("failure", "context");
  const next = event();
  await handlers.get("context")!(next);
  expect(output(next)).toContain("mnemo doctor");
  expect(output(next)).not.toContain("probe context");
  setFixture("failure", "");
  const recovered = event();
  await handlers.get("context")!(recovered);
  expect(output(recovered)).toContain("probe context");
  expect(await Bun.file(log).text()).toBe("publish\ninvoke\npublish\ninvoke\ninvoke\n");
});
