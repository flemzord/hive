package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const (
	piEventsSource  = "npm:@sanity-labs/pi-mcp-events"
	piEventsPackage = piEventsSource + "@0.2.1"
)

// Pi exposes PI_SESSION_ID to shell tools only. Register the server from
// session_start so the MCP tools, shell and Events transport share an identity.
// User extensions load before npm packages in Pi 1.10.
const piSessionExtension = `import { existsSync } from "node:fs";
import { join } from "node:path";
import { getAgentDir, type ExtensionAPI } from "@earendil-works/pi-coding-agent";

export default function (pi: ExtensionAPI) {
  const previous = new Map<string, string | undefined>();
  const set = (key: string, value: string) => {
    previous.set(key, process.env[key]);
    process.env[key] = value;
  };

  pi.on("session_start", (_, ctx) => {
    const session = process.env.HIVE_SESSION ||
      (process.env.T3CODE_THREAD_ID ? "t3:" + process.env.T3CODE_THREAD_ID : "pi:" + ctx.sessionManager.getSessionId());
    set("HIVE_SESSION", session);
    set("HIVE_TOOL", process.env.HIVE_TOOL || "pi");
    if (!process.env.PI_MCP_EVENTS_CONFIG && !existsSync(join(ctx.cwd, ".pi", "mcp-events.json"))) {
      set("PI_MCP_EVENTS_CONFIG", join(getAgentDir(), "mcp-events-hive.json"));
    }
    // The Events extension forwards only explicitly named environment values.
    const env: Record<string, string> = { HIVE_SESSION: session, HIVE_TOOL: process.env.HIVE_TOOL! };
    for (const key of ["HIVE_SERVER", "HIVE_DEV_USER", "XDG_CONFIG_HOME"]) {
      env[key] = process.env[key] || "";
      set("PI_" + key, env[key]);
    }
    pi.registerMcpServer("hive", { command: "hive", args: ["mcp"], env });
  });

  pi.on("session_shutdown", () => {
    for (const [key, value] of previous) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
    previous.clear();
  });
}
`

const piEventsConfig = `{
  "servers": {
    "hive": {
      "transport": "stdio",
      "command": "hive",
      "args": ["mcp"],
      "env": {
        "HIVE_SESSION": { "env": "HIVE_SESSION" },
        "HIVE_TOOL": { "env": "HIVE_TOOL" },
        "HIVE_SERVER": { "env": "PI_HIVE_SERVER" },
        "HIVE_DEV_USER": { "env": "PI_HIVE_DEV_USER" },
        "XDG_CONFIG_HOME": { "env": "PI_XDG_CONFIG_HOME" }
      }
    }
  }
}
`

func (s *setup) pi() {
	dir := os.Getenv("PI_CODING_AGENT_DIR")
	if dir == "" {
		dir = filepath.Join(s.home, ".pi", "agent")
	} else if !filepath.IsAbs(dir) {
		s.report("MCP", "error", "Use an absolute PI_CODING_AGENT_DIR")
		return
	}
	extension := filepath.Join("extensions", "pi-hive.ts")
	path := filepath.Join(dir, extension)
	if _, err := os.Lstat(path); err == nil && unmanagedPath(path) != nil {
		s.report("MCP and Events", "skipped", "Externally managed Pi extension at "+path)
		return
	}

	if s.mode != "uninstall" {
		var mcp struct{ MCPServers map[string]json.RawMessage }
		if err := readPiConfig(filepath.Join(dir, "mcp.json"), &mcp); err != nil {
			s.report("MCP", "error", "Cannot read Pi mcp.json")
			return
		}
		if mcp.MCPServers["hive"] != nil {
			s.report("MCP", "warning", "Existing mcp.json entry overrides the session server. Verify the Hive identity in /mcp")
		}
		if os.Getenv("PI_MCP_EVENTS_CONFIG") != "" {
			s.report("Events config", "warning", "PI_MCP_EVENTS_CONFIG takes precedence. Verify its Hive entry")
		}
	}
	ok := s.bundle("Pi session MCP and Events config", dir, map[string]string{
		extension: piSessionExtension, "mcp-events-hive.json": piEventsConfig,
	})
	if ok || s.mode != "install" {
		s.piEvents(dir)
	}
}

func readPiConfig(path string, value any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

// Pi accepts both a package source string and an object with resource filters.
// Never replace or remove a user-selected version or a customized package.
func piPackageState(path string) (exists, exact bool, err error) {
	var settings struct{ Packages []json.RawMessage }
	if err := readPiConfig(path, &settings); err != nil {
		return false, false, err
	}
	for _, entry := range settings.Packages {
		var source string
		plain := json.Unmarshal(entry, &source) == nil
		if !plain {
			var pkg struct{ Source string }
			if err := json.Unmarshal(entry, &pkg); err != nil {
				return false, false, err
			}
			source = pkg.Source
		}
		if source == piEventsSource || strings.HasPrefix(source, piEventsSource+"@") {
			return true, plain && source == piEventsPackage, nil
		}
	}
	return false, false, nil
}

func (s *setup) piEvents(dir string) {
	const label = "MCP Events extension"
	settings := filepath.Join(dir, "settings.json")
	exists, exact, err := piPackageState(settings)
	if err != nil {
		s.report(label, "error", "Cannot read Pi settings.json")
		return
	}
	owned := s.owned["events-package"] == settings
	if s.mode == "uninstall" {
		if !owned {
			s.report(label, "skipped", "No Hive-managed package")
			return
		}
		if !exists {
			delete(s.owned, "events-package")
			s.report(label, "changed", "Cleared missing package record")
			return
		}
		if !exact {
			s.report(label, "warning", "Package changed since installation, preserving it")
			return
		}
	} else if exists {
		if !exact {
			s.report(label, "warning", "Existing pi-mcp-events version or filters preserved, verify in /mcp-events status")
		} else if _, err := os.Stat(filepath.Join(dir, "npm", "node_modules", "@sanity-labs", "pi-mcp-events", "dist", "extension.js")); err == nil {
			s.report(label, "ok", piEventsPackage)
		} else {
			s.report(label, "warning", "Package configured but files not found. Run pi update --extensions")
		}
		return
	} else if s.mode == "doctor" {
		s.report(label, "error", "Missing "+piEventsPackage)
		return
	}

	for _, path := range []string{settings, filepath.Join(dir, "npm", "package.json"), filepath.Join(dir, "npm", "package-lock.json"), filepath.Join(dir, "npm", "node_modules")} {
		if err := unmanagedPath(path); err != nil {
			s.report(label, "warning", "Externally managed Pi package configuration, skipped "+piEventsPackage)
			return
		}
	}
	action := "install"
	if s.mode == "uninstall" {
		action = "remove"
	}
	detail := "pi " + action + " --no-approve " + piEventsPackage
	if s.dry {
		s.report(label, "planned", detail)
		return
	}
	_, err = s.run("pi", action, "--no-approve", piEventsPackage)
	exists, exact, verifyErr := piPackageState(settings)
	if err != nil || verifyErr != nil || (action == "install" && !exact) || (action == "remove" && exists) {
		s.report(label, "error", "Could not verify "+detail)
		return
	}
	if action == "install" {
		s.owned["events-package"] = settings
	} else {
		delete(s.owned, "events-package")
	}
	s.report(label, "changed", detail)
}
