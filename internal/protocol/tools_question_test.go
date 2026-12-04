package protocol

import "testing"

func TestQuestionMapsToDeclaredAskUserQuestion(t *testing.T) {
	renames := NewToolRenames()
	renames.Add("AskUserQuestion", "mcp_ask")
	renames.SetKnownOfficials([]string{"question", "askuserquestion"})
	if got := renames.Restore("question"); got != "AskUserQuestion" {
		t.Fatalf("Restore(question) = %q, want AskUserQuestion", got)
	}
	if renames.IsGhost("question") {
		t.Fatal("a declared AskUserQuestion tool must make question a non-ghost")
	}
}
