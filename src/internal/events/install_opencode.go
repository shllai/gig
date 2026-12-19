package events

import (
	"fmt"
	"strings"

	"github.com/sahil87/gig/internal/clis"
)

// openCodePluginBody renders the generated plugin. The native event → moment
// mapping and the caller's argv (substituted per moment) are embedded as
// literals; the file is generated from the definition, never shelled through.
func openCodePluginBody(def *clis.Definition, tool string, argv []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", managedByLine(tool))
	b.WriteString("// Installed by `gig events install`. Re-running install replaces this file;\n")
	b.WriteString("// `gig events rm` removes it. Reports OpenCode ROOT-session lifecycle events:\n")
	b.WriteString("// child/subagent sessions and unresolvable session ids are ignored, and every\n")
	b.WriteString("// error is swallowed so a hook can never break the agent.\n\n")

	b.WriteString(jsTables(def, argv))

	runtime := strings.ReplaceAll(openCodeRuntime, "PLUGIN_ID", tool)
	runtime = strings.Replace(runtime, "JS_REPORT_PLACEHOLDER", jsReportFor(def.Events.DisableEnv), 1)
	b.WriteString(runtime)
	return b.String()
}

// openCodeRuntime is the fixed plugin body, written against OpenCode 2.4.4's
// plugin API as read from the installed SDK embedded in the binary:
// `ctx.event.subscribe({types})` returns an async iterable (the plugin context
// factory wraps the event stream in `Plugin.Event.makeStreams`, whose value
// implements Symbol.asyncIterator), so the plugin iterates it with for await;
// `ctx.session.get` takes `{sessionID}` (the internal client calls
// `client.session.get({sessionID})` and the route is /api/session/:sessionID);
// the event envelope carries `type` and `data.sessionID`. The plugin uses
// node:child_process (Bun- and node-compatible) so the same file runs under
// plain node, which is how the test drives it.
const openCodeRuntime = `const rootCache = new Map();

async function sessionInfo(ctx, sessionID) {
  try {
    const sess = ctx && ctx.session;
    if (!sess || typeof sess.get !== "function") return null;
    const res = await sess.get({ sessionID });
    return (res && (res.data || res)) || null;
  } catch {
    return null; // unresolvable session: fail closed (never act on a maybe-child)
  }
}

async function isRoot(ctx, event, id) {
  if (!id) return false;
  if (event && event.type === "session.created") {
    const p = (event.data) || (event.properties) || {};
    const root = !p.parentID;
    rootCache.set(id, root);
    return root;
  }
  if (rootCache.has(id)) return rootCache.get(id);
  const info = await sessionInfo(ctx, id);
  const root = !!(info && !info.parentID);
  rootCache.set(id, root);
  return root;
}

` + "JS_REPORT_PLACEHOLDER" + `async function handle(ctx, event) {
  const defs = EVENTS[event && event.type];
  if (!defs) return;
  const p = (event.data) || (event.properties) || {};
  const id = p.sessionID || (p.info && p.info.id) || "";
  const status = (p.status && p.status.type) || "";
  for (const d of defs) {
    if (d.matcher && status !== d.matcher) continue;
    if (!(await isRoot(ctx, event, id))) continue;
    await report(d.moment, id);
  }
}

export default {
  id: "gig-PLUGIN_ID",
  async setup(ctx) {
    try {
      if (!ctx || !ctx.event || typeof ctx.event.subscribe !== "function") return;
      const stream = ctx.event.subscribe({ types: Object.keys(EVENTS) });
      if (!stream || typeof stream[Symbol.asyncIterator] !== "function") return;
      // Iterate without holding setup open: its return value is a disposer,
      // not a completion signal. Every error is swallowed.
      (async () => {
        try {
          for await (const event of stream) {
            await handle(ctx, event);
          }
        } catch {
          // never fail the agent
        }
      })();
    } catch {
      // never fail the agent
    }
  },
};
`

func init() {
	registerInstaller(clis.InstallerOpenCodePlugin, func() installer { return jsFileInstaller{body: openCodePluginBody} })
}
