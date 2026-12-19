package events

import (
	"fmt"
	"strings"

	"github.com/sahil87/gig/internal/clis"
)

// piExtensionBody renders the generated pi extension: gig owns the file, which
// default-exports a factory that subscribes to the moments' native events. The
// caller's argv (substituted per moment) is embedded as literals; the file is
// generated from the definition, never shelled through.
func piExtensionBody(def *clis.Definition, tool string, argv []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", managedByLine(tool))
	b.WriteString("// Installed by `gig events install`. Re-running install replaces this file;\n")
	b.WriteString("// `gig events rm` removes it. Reports pi lifecycle events: a handler with no\n")
	b.WriteString("// session id does nothing, and every error is swallowed so a hook can never\n")
	b.WriteString("// block a tool or break the agent.\n\n")
	b.WriteString(jsTables(def, argv))
	b.WriteString(jsReportFor(def.Events.DisableEnv))
	b.WriteString(piRuntime)
	return b.String()
}

// piRuntime is the fixed extension body, written against pi 1.9.0's extension
// API (docs/extensions.md): the default export is a factory receiving the
// ExtensionAPI, `pi.on(event, handler)` subscribes, and each handler receives
// (event, ctx) where `ctx.sessionManager.getSessionId()` names the session.
const piRuntime = `export default function (pi) {
  for (const event of Object.keys(EVENTS)) {
    try {
      pi.on(event, async (_event, ctx) => {
        try {
          const id = ctx && ctx.sessionManager && ctx.sessionManager.getSessionId();
          if (!id || typeof id !== "string") return;
          for (const d of EVENTS[event]) await report(d.moment, id);
        } catch {
          // never fail the agent
        }
      });
    } catch {
      // never fail the agent
    }
  }
}
`

func init() {
	registerInstaller(clis.InstallerPiExtension, func() installer { return jsFileInstaller{body: piExtensionBody} })
}
