package mcp

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/flemzord/hive/internal/skill"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const skillURI = "skill://hive/SKILL.md"

type skillEntry struct {
	URI         string            `json:"uri"`
	Frontmatter map[string]string `json:"frontmatter"`
	Resources   []skillResource   `json:"resources"`
}

type skillResource struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

type skillResult struct {
	sdk.ResultBase
	sdk.Cacheable
	ResultType string       `json:"resultType"`
	Skills     []skillEntry `json:"skills,omitempty"`
	Skill      *skillEntry  `json:"skill,omitempty"`
}

func registerSkills(s *sdk.Server) {
	// The bundled skill has exactly two plain, single-line frontmatter fields.
	// TestSkillDiscovery checks that this matches the complete published header.
	header, _, _ := strings.Cut(strings.ReplaceAll(skill.Markdown, "\r\n", "\n"), "\n---\n")
	_, description, _ := strings.Cut(header, "\ndescription: ")
	entry := skillEntry{
		URI:         skillURI,
		Frontmatter: map[string]string{"name": "hive", "description": description},
	}
	cache := sdk.Cacheable{CacheScope: "public"}
	for _, file := range skill.Files() {
		uri := "skill://hive/" + file.Path
		entry.Resources = append(entry.Resources, skillResource{
			URI:    uri,
			Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(file.Text))),
			Size:   len(file.Text),
		})
		resource := &sdk.Resource{
			URI: uri, Name: file.Path, MIMEType: "text/markdown", Size: int64(len(file.Text)),
		}
		if uri == skillURI {
			resource.Name, resource.Description = "hive", description
		}
		s.AddResource(resource, func(context.Context, *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
			return &sdk.ReadResourceResult{
				Cacheable: cache,
				Contents:  []*sdk.ResourceContents{{Text: file.Text}},
			}, nil
		})
	}

	if err := sdk.AddReceivingCustomMethod(s, "skills/list", func(_ context.Context, _ *sdk.ServerSession, p *sdk.ListResourcesParams) (*skillResult, error) {
		if p != nil && p.Cursor != "" {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "invalid skills cursor"}
		}
		return &skillResult{Cacheable: cache, ResultType: "complete", Skills: []skillEntry{entry}}, nil
	}); err != nil {
		panic(err)
	}
	if err := sdk.AddReceivingCustomMethod(s, "skills/get", func(_ context.Context, _ *sdk.ServerSession, p *sdk.ReadResourceParams) (*skillResult, error) {
		if p == nil || p.URI != skillURI {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "unknown skill URI"}
		}
		return &skillResult{Cacheable: cache, ResultType: "complete", Skill: &entry}, nil
	}); err != nil {
		panic(err)
	}
}
