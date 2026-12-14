package mcp_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/flemzord/hive/internal/cli"
	"github.com/flemzord/hive/internal/mcp"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type skillResponse struct {
	sdk.ResultBase
	ResultType string           `json:"resultType"`
	TTLMs      *int             `json:"ttlMs"`
	CacheScope string           `json:"cacheScope"`
	Skills     []map[string]any `json:"skills"`
	Skill      map[string]any   `json:"skill"`
}

func TestSkillDiscovery(t *testing.T) {
	const uri = "skill://hive/SKILL.md"
	ctx := t.Context()
	st, ct := sdk.NewInMemoryTransports()
	server, err := mcp.New("test", nil).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	if err := sdk.AddSendingCustomMethod[*sdk.ListResourcesParams, *skillResponse](client, "skills/list"); err != nil {
		t.Fatal(err)
	}
	if err := sdk.AddSendingCustomMethod[*sdk.ReadResourceParams, *skillResponse](client, "skills/get"); err != nil {
		t.Fatal(err)
	}
	session, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	caps := session.InitializeResult().Capabilities
	if caps.Resources == nil || caps.Extensions["io.modelcontextprotocol/skills"] == nil {
		t.Fatalf("missing skills capabilities: %+v", caps)
	}

	list, err := sdk.CallCustomMethod[*sdk.ListResourcesParams, *skillResponse](ctx, session, "skills/list", &sdk.ListResourcesParams{})
	if err != nil || len(list.Skills) != 1 {
		t.Fatalf("skill list: %+v, %v", list, err)
	}
	get := func(uri string) (*skillResponse, error) {
		return sdk.CallCustomMethod[*sdk.ReadResourceParams, *skillResponse](ctx, session, "skills/get", &sdk.ReadResourceParams{URI: uri})
	}
	got, err := get(uri)
	if err != nil || !reflect.DeepEqual(got.Skill, list.Skills[0]) {
		t.Fatalf("skills/get disagrees with skills/list: %+v, %v", got, err)
	}
	for _, result := range []*skillResponse{list, got} {
		if result.ResultType != "complete" || result.TTLMs == nil || result.CacheScope != "public" {
			t.Fatalf("invalid result metadata: %+v", result)
		}
	}

	path, err := cli.InstallSkill(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"SKILL.md", "references/claude.md", "references/cli.md", "references/codex.md", "references/pi.md"}
	resources, err := session.ListResources(ctx, nil)
	if err != nil || len(resources.Resources) != len(names) {
		t.Fatalf("resources/list: %+v, %v", resources, err)
	}
	byURI := make(map[string]*sdk.Resource)
	for _, res := range resources.Resources {
		byURI[res.URI] = res
	}
	var manifest []any
	var main string
	for _, name := range names {
		resourceURI := "skill://hive/" + name
		res := byURI[resourceURI]
		read, err := session.ReadResource(ctx, &sdk.ReadResourceParams{URI: resourceURI})
		if res == nil || err != nil || len(read.Contents) != 1 {
			t.Fatalf("resources/read %s: %+v, %v", resourceURI, read, err)
		}
		file := read.Contents[0]
		data, err := os.ReadFile(filepath.Join(filepath.Dir(path), name))
		if err != nil || file.URI != resourceURI || file.MIMEType != "text/markdown" || file.Text != string(data) || res.Size != int64(len(data)) {
			t.Fatalf("resource %s differs from the installed skill: %v", name, err)
		}
		if resourceURI == uri {
			main = file.Text
		} else if !strings.Contains(main, "]("+name+")") {
			t.Fatalf("missing link to %s in SKILL.md", name)
		}
		manifest = append(manifest, map[string]any{
			"uri":    resourceURI,
			"size":   float64(len(data)),
			"digest": fmt.Sprintf("sha256:%x", sha256.Sum256(data)),
		})
	}
	res := byURI[uri]
	header, _, ok := strings.Cut(strings.ReplaceAll(main, "\r\n", "\n"), "\n---\n")
	if !ok || res.Name != "hive" || res.Description == "" || strings.Contains(res.Description, "\n") || header != "---\nname: hive\ndescription: "+res.Description {
		t.Fatalf("unexpected skill frontmatter: %q", header)
	}
	expected := map[string]any{
		"uri":         uri,
		"frontmatter": map[string]any{"name": res.Name, "description": res.Description},
		"resources":   manifest,
	}
	if !reflect.DeepEqual(got.Skill, expected) {
		t.Fatalf("invalid manifest: %+v", got.Skill)
	}

	_, getErr := get("skill://other/SKILL.md")
	_, readErr := session.ReadResource(ctx, &sdk.ReadResourceParams{URI: "skill://hive/extra.md"})
	_, cursorErr := sdk.CallCustomMethod[*sdk.ListResourcesParams, *skillResponse](ctx, session, "skills/list", &sdk.ListResourcesParams{Cursor: "unknown"})
	for _, err := range []error{getErr, readErr, cursorErr} {
		var rpcErr *jsonrpc.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams {
			t.Fatalf("want invalid params, got %v", err)
		}
	}
}
