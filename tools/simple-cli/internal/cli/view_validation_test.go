package cli

import (
	"testing"

	"simple-cli/internal/config"
)

func TestValidateViewBlocks(t *testing.T) {
	tests := []struct {
		name   string
		table  string
		fields map[string]any
		want   int
	}{
		{"valid space", "space", map[string]any{"kind": "embedded"}, 0},
		{"invalid space", "space", map[string]any{"kind": "standalone"}, 1},
		{"valid record", "custom_view", map[string]any{"type": "record", "customization": `{"actions":[{"name":"save","logic":"save"}]}`}, 0},
		{"legacy dashboard", "custom_view", map[string]any{"type": "dashboard", "customization": `{"actions":[{"is_active":true}]}`}, 0},
		{"invalid record", "custom_view", map[string]any{"type": "record", "customization": `{"views":[],"actions":[{"name":"save","selection":"single","is_active":true}]}`}, 3},
		{"invalid list", "custom_view", map[string]any{"type": "list", "customization": `{"actions":[{"name":"save"}]}`}, 1},
		{"action condition", "custom_view", map[string]any{"type": "record", "customization": `{"actions":[{"name":"save","when":{"status":{"_eq":"open"}}}]}`}, 1},
		{"invalid JSON", "custom_view", map[string]any{"type": "record", "customization": "{"}, 1},
		{"cross-file variable", "custom_view", map[string]any{"type": "record", "customization": "$var('shared_view') |> $json()"}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			block := config.SCLBlock{Key: "set", Name: []any{tt.table, "example"}}
			for key, value := range tt.fields {
				block.Children = append(block.Children, config.SCLBlock{Key: key, Value: value})
			}
			if got := validateViewBlocks("example.scl", []config.SCLBlock{block}); len(got) != tt.want {
				t.Fatalf("findings = %#v, want %d", got, tt.want)
			}
		})
	}
}
