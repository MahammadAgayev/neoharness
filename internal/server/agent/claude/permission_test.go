package claude

import "testing"

func TestPromptReplyDeny(t *testing.T) {
	got := Prompt{}.Reply(false, "", nil)
	if got != `{"behavior":"deny","message":"The person denied this."}` {
		t.Errorf("deny reply = %s", got)
	}
}
