package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyFeatureDataMigratesToPluginState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.json")
	data := `{"name":"api","recap":"Ready for review","todos":[{"id":"a","text":"Run tests","state":"done"}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	session, err := readSessionFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(session.SessionPlugins["recap"]["text"]); got != `"Ready for review"` {
		t.Fatalf("recap = %s", got)
	}
	if got := string(session.ConversationPlugins["todo"]["list"]); got != `[{"id":"a","text":"Run tests","state":"done"}]` {
		t.Fatalf("todo state = %s", got)
	}
}
