package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uesteibar/aeat-cli/internal/i18n"
)

// skillFile is the agent skill that aeat agent-guide prints.
var skillFile = filepath.Join("..", "..", "skills", "aeat-notifications", "SKILL.md")

func TestAgentGuidePrintsTheSkillWithoutABroker(t *testing.T) {
	want, err := os.ReadFile(skillFile)
	if err != nil {
		t.Fatal(err)
	}
	c := callerOf(t, shortDir(t)) // no broker configured
	for _, lang := range []i18n.Lang{i18n.ES, i18n.EN} {
		r := c.run("agent-guide", "--lang", string(lang))
		wantExit(t, r, 0)
		if r.out != string(want) {
			t.Fatalf("%s: agent-guide is not the skill file:\n%s", lang, r.out)
		}
	}
	got := decodeResult[struct {
		Guide string `json:"guide"`
	}](t, c.run("agent-guide", "--json").response(t))
	if got.Guide != string(want) {
		t.Fatalf("agent-guide --json: %q", got.Guide)
	}
	wantExit(t, c.run("agent-guide", "extra"), 2)
}

func TestNotificationsHelpPointsToTheAgentGuide(t *testing.T) {
	c := callerOf(t, shortDir(t))
	for _, lang := range []i18n.Lang{i18n.ES, i18n.EN} {
		r := c.run("notifications", "--help", "--lang", string(lang))
		if !strings.Contains(r.out, "aeat agent-guide") {
			t.Fatalf("%s: notifications --help does not name aeat agent-guide:\n%s", lang, r.out)
		}
	}
}
