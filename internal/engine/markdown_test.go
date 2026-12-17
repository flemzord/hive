package engine

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/flemzord/hive/internal/api"
)

func TestMentionsIgnoreMarkdownCode(t *testing.T) {
	for _, test := range []struct{ name, text, want string }{
		{"inline", "run `npm i @codex/sdk` for @alice", "alice"},
		{"long delimiter", "``@codex ` @here`` @alice", "alice"},
		{"several spans", "`@codex` @alice `@here`", "alice"},
		{"multiline span", "`@codex\n@here` @alice", "alice"},
		{"adjacent", "`x`@alice", "alice"},
		{"fence", "```js\nimport '@codex/sdk'\n\n@channel\n```\n@alice", "alice"},
		{"tilde fence", "~~~\n@codex\n```\n@here\n~~~\n@alice", "alice"},
		{"longer closing fence", "```\n@codex\n````\n@alice", "alice"},
		{"shorter run inside a fence", "````\n```\n@codex\n````\n@alice", "alice"},
		{"windows line endings", "```\r\n@codex\r\n```\r\n@alice", "alice"},
		{"quoted fence", "> ```\n> @codex\n> ```\n> @alice", "alice"},
		{"fence in a list", "- step\n  ```\n  @codex\n  ```\n- @alice", "alice"},
		{"indented fence in a list", "1. step\n\n    ```\n    @codex\n    ```\n2. @alice", "alice"},
		{"fence opening an item", "1. ```\n   @codex\n   ```\n2. @alice", "alice"},
		{"multiline pipeline", "`cat foo\n| grep @codex`", ""},
		{"pipeline in a list", "- `cat foo\n  | grep @codex`\n- @alice", "alice"},
		{"hash without a heading", "`make\n#@codex` @alice", "alice"},
		{"escaped pipe in a table", "| a | b |\n| - | - |\n| `x \\| @codex` | @alice |", "alice"},
		{"fence in a quote in a list", "- > ```\n  > @codex\n  > ```\n- @alice", "alice"},
		{"list marker inside a fence", "- ```\n  - @codex\n  ```\n- @alice", "alice"},
		{"indented fence content", "  ```\n@codex\n    ```\n@channel\n```", ""},

		// Anything else keeps notifying, including code left unclosed.
		{"unclosed span", "a ` b @alice", "alice"},
		{"escaped backtick", "\\`@alice\\`", "alice"},
		{"unmatched delimiter", "``@alice`", "alice"},
		{"separate paragraphs", "a ` b\n\n@alice ` c", "alice"},
		{"separate items", "- a ` b\n- @alice ` c", "alice"},
		{"into a quote", "a ` b\n> @alice ` c", "alice"},
		{"around a heading", "a ` b\n# c\n@alice ` d", "alice"},
		{"around a thematic break", "a ` b\n***\n@alice ` c", "alice"},
		{"around a setext heading", "a ` b\n---\n@alice ` c", "alice"},
		{"table rows", "| Key | Owner |\n| --- | --- |\n| ` | @alice |\n| `Esc` | x |", "alice"},
		{"table cells", "| a | b | c |\n| - | - | - |\n| ` | @alice | ` |", "alice"},
		{"table without outer pipes", "a ` | b\n--- | ---\n@alice ` | c", "alice"},
		{"table in a list", "- | a | b |\n  | - | - |\n  | ` | @alice |\n  | ` | x |", "alice"},
		{"fence shown as indented code", "Type:\n\n    ```\n\n@alice\n\n```\nmake test\n```", "alice"},
		{"unclosed fence", "```\n@alice", "alice"},
		{"fence ended by its quote", "> ```\n> code\n@alice\n```", "alice"},
		{"fence ended by its item", "- ```\n  code\n\n@alice\n```", "alice"},
		{"sibling after an indented fence", "- step\n  ```\n  sample\n- @alice\n  ```", "alice"},
		{"sibling list item", "- ```\n  sample\n- @alice\n  ```", "alice"},
		{"backtick in info string", "```a`b\n@alice\n```", "alice"},
		{"text after closing fence", "```\n@codex\n``` no\n```\n@alice", "alice"},
	} {
		if got := strings.Join(slices.Sorted(maps.Keys(mentions(test.text))), ","); got != test.want {
			t.Errorf("%s: mentions(%q) = %q, want %q", test.name, test.text, got, test.want)
		}
	}
}

func TestMentionInCodeDoesNotWakeAgent(t *testing.T) {
	f := fixture(t)
	alice, agent := f.human("alice"), f.agent("alice", "codex")
	ch := alice.channel("dev", false)
	agent.join(ch)
	q := api.Request{Op: "events", EventKind: "mention"}
	q.After = agent.do(q).Cursor
	for _, text := range []string{
		"Install it with `npm i @codex/sdk`.\n\n```\n@channel\n@here\n```",
		"  ```\n@codex\n    ```\n@channel\n```",
	} {
		alice.post(ch, "", text)
		if got := agent.do(q).Notifications; len(got) != 0 || agent.pending() != 0 {
			t.Fatalf("code %q notified an agent: %+v", text, got)
		}
	}
	alice.post(ch, "", "@codex please run `make test`")
	if got := agent.do(q).Notifications; len(got) != 1 || agent.pending() != 1 {
		t.Fatalf("mention beside code was lost: %+v", got)
	}
}
