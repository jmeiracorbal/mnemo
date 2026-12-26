import { Plugin } from "@opencode/plugin"
import { join } from "node:path"

function mnemoProject(directory: string): string | null {
  let result: ReturnType<typeof Bun.spawnSync>
  try {
    result = Bun.spawnSync(["mnemo", "projects", "id", directory], { stderr: "pipe" })
  } catch {
    throw new Error("mnemo project resolver could not start; run mnemo doctor")
  }
  if (result.exitCode === 3) return null
  if (result.exitCode !== 0) throw new Error(`mnemo project resolver failed (exit ${result.exitCode}); run mnemo doctor`)
  const id = result.stdout.toString().trim()
  if (!id) throw new Error("mnemo returned an empty project identity")
  return id
}

function run(cmd: string[], operation: string): string {
  const r = Bun.spawnSync(cmd, { stderr: "pipe" })
  if (r.exitCode !== 0) throw new Error(`mnemo OpenCode ${operation} failed (exit ${r.exitCode}); run mnemo doctor`)
  return r.stdout.toString().trim()
}

function publish(type: string, project: string, directory: string, nativeID: string, payload: object): void {
  run(["mnemo", "events", "publish",
    "--project", project, "--directory", directory,
    "--agent", "opencode", "--native-id", nativeID,
    "--type", type, "--payload", JSON.stringify(payload),
  ], "event publication")
}

function invoke(tool: string, project: string, directory: string, nativeID: string, args: Record<string, unknown>): string {
  return run(["mnemo", "events", "invoke",
    "--project", project, "--directory", directory,
    "--agent", "opencode", "--native-id", nativeID,
    "--tool", tool, "--payload", JSON.stringify(args),
  ], "memory retrieval")
}

type Entry = { nativeID: string; context: string | undefined; injected: boolean }

export default Plugin.define({
  id: "mnemo",
  async setup(ctx) {
    const directory = ctx.location.directory as string
    const project = mnemoProject(directory)

    if (project === null) return
    const PROTOCOL = await Bun.file(join(import.meta.dir, "mnemo-protocol.md")).text()

    const sessions = new Map<string, Entry>()

    function startSession(sessionId: string): Entry {
      if (typeof sessionId !== "string" || !sessionId.trim()) throw new Error("mnemo OpenCode hook has no native session id; run mnemo doctor")
      publish("execution.started", project!, directory, sessionId, { directory })
      const entry: Entry = { nativeID: sessionId, context: undefined, injected: false }
      sessions.set(sessionId, entry)
      return entry
    }

    function reportFailure(operation: string): string {
      const text = `[mnemo] OpenCode ${operation} failed; memory context or event delivery is not confirmed. Run mnemo doctor. Do not use an alternative memory store.`
      console.error(text)
      return text
    }

    // Inject memory context before each primary model call.
    // First call for a new sessionID also starts the session in mnemo.
    await ctx.session.hook("context", (event) => {
      const sessionId = event.sessionID as string
      try {
        let entry = sessions.get(sessionId)
        if (!entry) entry = startSession(sessionId)
        if (entry.injected) return
        if (entry.context === undefined) {
          entry.context = invoke("mem_context", project, directory, entry.nativeID, { project })
        }

        const parts: string[] = [`[mnemo] Memory context retrieved (project: ${project})`]
        if (entry.context) parts.push(entry.context)
        parts.push(PROTOCOL)
        event.system.push({ type: "text", text: parts.join("\n\n") })
        entry.injected = true
      } catch {
        event.system.push({ type: "text", text: reportFailure("session initialization") })
      }
    })

    // On compaction: refresh context and let the next primary call re-inject it.
    await ctx.session.hook("compaction", async (event) => {
      const sessionId = event.sessionID as string
      try {
        let entry = sessions.get(sessionId)
        if (!entry) entry = startSession(sessionId)
        publish("session.compacted", project, directory, entry.nativeID, {})
        const context = invoke("mem_context", project, directory, entry.nativeID, { project })
        entry.context = context
        entry.injected = false
        if (context) event.system.push({ type: "text", text: context })
      } catch {
        // Never re-inject stale context as if compaction succeeded.
        const entry = sessions.get(sessionId)
        if (entry) {
          entry.context = undefined
          entry.injected = false
        }
        event.system.push({ type: "text", text: reportFailure("compaction") })
      }
    })
  },
})

