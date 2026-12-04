package protocol

import "testing"

func TestToolRenamesCrossGenerationResolution(t *testing.T) {
	renames := NewToolRenames()
	renames.Add("shell", "mcp_shell")
	renames.Add("task", "mcp_task")
	renames.SetKnownOfficials([]string{"bash", "shell", "todowrite", "task", "subagent"})

	cases := []struct{ in, want string }{
		{"bash", "shell"},
		{"shell", "shell"},
		{"task", "task"},
		{"subagent", "task"},
		{"agent", "task"},
		{"todowrite", "todowrite"},
		{"mcp_shell", "shell"},
	}
	for _, test := range cases {
		if got := renames.Restore(test.in); got != test.want {
			t.Errorf("Restore(%q) = %q, want %q", test.in, got, test.want)
		}
	}
	ghosts := map[string]bool{"todowrite": true, "bash": false, "shell": false, "subagent": false, "mcp_shell": false, "unrelated": false}
	for name, want := range ghosts {
		if got := renames.IsGhost(name); got != want {
			t.Errorf("IsGhost(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestToolRenamesArgumentTranslation(t *testing.T) {
	renames := NewToolRenames()
	clientSchema := map[string]any{"properties": map[string]any{
		"path":   map[string]any{"type": "string"},
		"offset": map[string]any{"type": "integer"},
	}}
	officialSchema := map[string]any{"properties": map[string]any{
		"filePath": map[string]any{"type": "string"},
		"offset":   map[string]any{"type": "integer"},
	}}
	renames.SetToolParameters("read", clientSchema, officialSchema)
	if !renames.HasParameterMap("read") {
		t.Fatal("expected a recorded parameter map")
	}
	arguments := map[string]any{"filePath": "/tmp/x", "offset": float64(2)}
	if !renames.TranslateArguments("read", arguments) {
		t.Fatal("official-shaped arguments were not translated")
	}
	if arguments["path"] != "/tmp/x" || arguments["offset"] != float64(2) || arguments["filePath"] != nil {
		t.Fatalf("unexpected translated arguments: %v", arguments)
	}
	clientShaped := map[string]any{"path": "/tmp/y"}
	if renames.TranslateArguments("read", clientShaped) {
		t.Fatalf("client-shaped arguments must not change: %v", clientShaped)
	}
	if clientShaped["path"] != "/tmp/y" {
		t.Fatalf("client-shaped arguments were damaged: %v", clientShaped)
	}
	other := map[string]any{"query": "x"}
	if renames.TranslateArguments("websearch", other) {
		t.Fatal("arguments for a tool without a schema must not change")
	}
}

func TestNilToolRenamesAreSafe(t *testing.T) {
	var renames *ToolRenames
	renames.SetKnownOfficials([]string{"todowrite"})
	renames.SetToolParameters("read", nil, nil)
	if renames.IsGhost("todowrite") || renames.HasParameterMap("read") {
		t.Fatal("nil renames must not report ghosts or parameter maps")
	}
	arguments := map[string]any{"filePath": "/tmp/x"}
	if renames.TranslateArguments("read", arguments) || arguments["filePath"] != "/tmp/x" {
		t.Fatal("nil renames must leave arguments alone")
	}
	if got := renames.Restore("bash"); got != "bash" {
		t.Fatalf("nil Restore = %q", got)
	}
}
