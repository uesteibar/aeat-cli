// Package skills embeds the agent skills of this folder, so that the CLI
// prints the same text an agent installs: one source for each guide.
package skills

import _ "embed"

// AEATNotifications is aeat-notifications/SKILL.md, printed by aeat agent-guide.
//
//go:embed aeat-notifications/SKILL.md
var AEATNotifications string
